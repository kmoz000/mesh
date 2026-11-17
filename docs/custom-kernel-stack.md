# Custom kernel stack: WantasticMesh signature modules

Research document — 2026-11-17.
**Status:** Phase 1–2 (pure userspace) **implemented and tested**. Phase 3 kernel module code written (pending QSDK headers to build).

---

## 0. Executive summary

This document evaluates seven approaches to giving WantasticMesh its own
kernel-level stack, replacing QCA EasyMesh primitives with a bespoke transport,
event, and identity layer. The assessment is grounded in the actual T2 hardware
(IPQ9574, kernel 5.4.213, proprietary `wifi_3_0.ko`/`umac.ko`/`qca_ol.ko`
driver stack) rather than a hypothetical mac80211 target.

**Phase 1 — implemented (pure userspace, no kernel code):**

1. ✅ nl80211 multicast subscription (`internal/nl80211/`): `EventListener` with `mlme`/`scan`/`regulatory` groups, `Event` type, `parseMcastGroups`, `parseEvent`. 12 tests.
2. ✅ hostapd persistent event listener (`internal/hostapd/`): typed `StaEvent`/`CSAEvent`/`DFSEvent` parsing, `EventHandler` interface, `Listener` with ATTACH + fd-for-ppoll. 12 tests.
3. ✅ Vendor IE injection (`internal/vendorie/`): `Build`/`Parse`/`Hex` for 19-byte IE (OUI `03:57:4D`), `Inject`/`Clear` via hostapd. 34 tests.
4. ✅ BSS_TM_REQ steering (`internal/steering/`): `Request.Command()` builder, `OperatingClass`/`PhyType` helpers. 14 tests.

**Phase 2 — implemented (pure userspace optimizations):**

5. ✅ TPACKET_V3 mmap ring (`internal/transport/ring_linux.go`): zero-copy AF_PACKET ring with 10 ms retire timeout. Pure Go syscalls.
6. ✅ NL80211_CMD_FRAME for BTM (`internal/nl80211/` + `internal/steering/btmframe.go`): raw 802.11v action frame builder + nl80211 frame TX. Hostapd-independent steering for mesh-point interfaces.
7. ✅ QCA vendor commands (`internal/nl80211/`): CMD_VENDOR (103) wrapper with QCA OUI and known subcmd IDs.
8. ✅ CharDev client (`internal/transport/chardev_linux.go`): Go client for `/dev/wmesh` character device.

**Phase 3 — code written, pending QSDK kernel headers to build:**

9. `kernel/wmesh_ethertype/`: EtherType 0x88B5 protocol handler + `/dev/wmesh` chardev. OpenWrt package.
10. `kernel/wmesh_genl/`: WMESH genetlink family + Go client (`internal/wmeshgenl/`). OpenWrt package.

**Not recommended at this time:**

11. eBPF/XDP — no driver-native XDP on qca-wifi; generic mode has no advantage.
7. Forking the proprietary driver — no source, no ABI contract.

---

## 1. Platform reality check

### 1.1 Kernel and driver

| Fact | Value | Source |
|---|---|---|
| Kernel | `5.4.213` (2023-10-05 build) | `research/DEVICE-BASELINE.md`, `build/platform/wmeshd-t2-5.4.213-candidate.tar.gz` |
| Wi-Fi driver | Proprietary `wifi_3_0.ko` + `umac.ko` + `qca_ol.ko` + `cfg80211.ko` | `lsmod` from `inventory/t2-a.txt` |
| Driver type | QCA proprietary offload (`qca-wifi`), NOT `ath11k`/`ath12k`/mac80211 | wifi_3_0 is the data-path module; umac is the unified MAC |
| OpenWrt base | 19.07-SNAPSHOT `r0+12862-9cb0f0101bca` | `uname` / banner |
| libc | musl aarch64 | `vendor-sysroot/lib/ld-musl-aarch64.so.1` |
| QSDK label | Unverified; firmware does not self-identify as QSDK 12 or 13 | `research/DEVICE-BASELINE.md` |

**Critical implication:** `ath11k`/`ath12k` are not loaded. There are no
`ieee80211_ops` callbacks to hook, no mac80211 TX/RX path, and no open-source
driver to extend. Task section 4 (ath11k/ath12k hooks) is **not applicable** to
the current hardware. Any kernel extension that touches the Wi-Fi path must go
through `cfg80211` vendor commands or the standard nl80211 ABI, exactly as the
daemon already does.

### 1.2 Kernel headers and module buildability

**This is the #1 risk for any kernel module work.** An out-of-tree module must
match the running kernel's exact `vermagic` string (`5.4.213 SMP preempt
mod_unload aarch64`). Building requires:

- Exact kernel `.config` from the firmware build
- Exact `Module.symvers` (exported symbol CRC table)
- Kernel headers matching the build tree's `include/` layout
- An aarch64 cross-compiler matching the firmware's toolchain (GCC version, musl)

**Current state:** `vendor-sysroot/` contains only musl libc and userspace
libraries. There are no kernel headers, no `.config`, no `Module.symvers`.
Until these are obtained from the firmware vendor or extracted from a QSDK build
environment, **no out-of-tree module can be built or loaded on the T2 devices.**

If QSDK 12/13 ships a newer kernel (5.15 or 6.1), the entire module must be
rebuilt for that version. The `struct genl_family` ABI changed between 5.4 and
6.1 (`.policy` moved per-operation; `.resv_start_op` required in 6.1). Any
module sketch must handle this via `#if LINUX_VERSION_CODE` guards.

### 1.3 Existing QCA precedent: `emesh-sp.ko`

The devices already load `kmod-emesh-sp`, which registers its own genetlink
family (`SP_GNL_*` attributes) for SAWF/SCS/MSCS QoS policy. This proves that
out-of-tree genetlink modules do work on this kernel — **if** they match vermagic.
The `emesh-sp.ko` module's exports (`sp_mapdb_*`) are visible from the binary;
its genl family is documented in `research/NL80211-VENDOR-MAP.md` section 3d.
This is the closest on-device precedent for the proposed WMESH genl family.

---

## 2. Architecture: proposed kernel-to-userspace stack

```
┌─────────────────────────────────────────────────────────────┐
│                     wmeshd (Go, pure syscall)               │
│  ┌──────────┐  ┌──────────┐  ┌────────┐  ┌──────────────┐  │
│  │transport/│  │nl80211/  │  │hostapd/│  │wmesh-genl    │  │
│  │raw_linux │  │client    │  │control │  │client (new)  │  │
│  └────┬─────┘  └────┬─────┘  └───┬────┘  └──────┬───────┘  │
│       │              │            │               │          │
└───────┼──────────────┼────────────┼───────────────┼──────────┘
        │              │            │               │
   ─────┼──────────────┼────────────┼───────────────┼──────────
   K    │              │            │               │
   E    ▼              ▼            ▼               ▼
   R  AF_PACKET     NETLINK      Unix dgram    NETLINK_GENERIC
   N  SOCK_DGRAM    GENERIC      (hostapd)     (WMESH family)
   E    │              │            │               │
   L    ▼              ▼            ▼               ▼
     dev_add_pack   cfg80211     hostapd       wmesh_genl.ko
     (0x88B5)       + nl80211    ctrl i/f      (new module)
        │              │            │               │
        ▼              ▼            ▼               ▼
     Ethernet     qca-wifi      qca-wifi       dev_add_pack
     bridge       proprietary   proprietary    + netdev notif
                  driver        driver

   CURRENT ───────────────────────── NEW (DEFERRED) ──────────
```

The left three columns (AF_PACKET, nl80211, hostapd) are the **existing**
transport and telemetry paths in `internal/transport/`, `internal/nl80211/`,
and `internal/hostapd/`. The right column is the proposed custom genl module,
deferred until kernel headers are available.

---

## 3. Comparison: transport approaches

### 3.1 Latency and throughput comparison

| Approach | Kernel code? | Latency (est.) | Throughput | Complexity | Status |
|---|---|---|---|---|---|
| **AF_PACKET SOCK_DGRAM** (current) | No | ~20-50 μs | Good for control | Lowest | **In production** |
| **AF_PACKET TPACKET_V3 mmap** | No | ~5-15 μs | Zero-copy, highest | Medium | Available on 5.4 |
| **Custom kernel module** (`dev_add_pack`) | Yes | ~1-5 μs | Direct, kernel-managed | High | **Blocked** on headers |
| **XDP (generic/skb mode)** | Needs BPF | ~15-30 μs (generic) | No gain over AF_PACKET | High | Not useful |
| **XDP (driver-native)** | Needs driver | ~2-5 μs | True zero-copy | Infeasible | **Not supported** on qca-wifi |
| **TC-BPF** | Needs BPF | ~10-20 μs (egress only) | Egress prioritization | Medium | 5.4 support varies |

### 3.2 Honest assessment: does latency matter?

The wmeshd control plane operates at these cadences:

- Tick interval: **500 ms** (controller) / **2 s** (agent) — `roles.go` lines 42-43
- Announce interval: **2 s** — `tickInterval` in `roles.go`
- Radio probe: **30 s** — `radioRefreshInterval`
- Backhaul check: **2 s** — `backhaulCheck`
- TDMA airtime planner: **2 s** default — `tdma_manager.go`

The difference between 20 μs (AF_PACKET) and 2 μs (kernel module) is
**0.001%** of the fastest tick. Even the TDMA scheduler, which is the most
latency-sensitive component, operates at second-scale intervals and uses
nl80211 `SET_STATION` to program kernel/firmware weights — the actual
sub-millisecond scheduling happens in firmware, not in wmeshd.

**Verdict:** The current AF_PACKET path is not a bottleneck. A faster transport
would not produce a measurable improvement in mesh convergence, healing time,
or steering latency. The only scenario where sub-10 μs matters is a future
time-synchronized protocol (sub-ms TDMA slot assignment), which does not exist
yet.

### 3.3 AF_PACKET TPACKET_V3 mmap ring (the middle ground)

If a future need arises, TPACKET_V3 is the correct next step before any kernel
module. It provides zero-copy frame delivery through a shared mmap ring between
kernel and userspace, with ~5-15 μs latency and no kernel code.

```
                     Go userspace
                         │
                    mmap'd ring
                    ┌─────────┐
                    │ block 0 │ ◄── kernel writes frames
                    │ block 1 │     userspace polls / reads
                    │ block 2 │
                    └─────────┘
                         │
                    AF_PACKET socket
                    (TPACKET_V3)
```

Pure Go implementation using raw syscalls (no CGo):

```go
// Sketch: TPACKET_V3 ring setup (pure syscall, no CGo)
// File: internal/transport/ring_linux.go

const (
    TPACKET_V3       = 2
    PACKET_RX_RING   = 5
    PACKET_TX_RING   = 13
    PACKET_VERSION   = 10
    PACKET_TIMESTAMP = 17
)

// tpacketReq3 is struct tpacket_req3 (28 bytes on all architectures).
type tpacketReq3 struct {
    BlockSize       uint32
    BlockNr         uint32
    FrameSize       uint32
    FrameNr         uint32
    RetireBlkTov    uint32 // ms, timeout to retire an incomplete block
    SizeofPriv      uint32
    FeatureReqWord  uint32
}

// RingRaw wraps an AF_PACKET socket with a TPACKET_V3 mmap ring.
type RingRaw struct {
    fd       int
    ring     []byte        // mmap'd region
    blockNr  int
    blockSz  int
    cursor   int
}

func OpenRing(ethertype uint16, blockSize, blockCount int) (*RingRaw, error) {
    proto := htons(ethertype)
    fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_DGRAM, int(proto))
    if err != nil {
        return nil, err
    }
    // Set TPACKET version
    if err := syscall.SetsockoptInt(fd, syscall.SOL_PACKET, PACKET_VERSION, TPACKET_V3); err != nil {
        syscall.Close(fd)
        return nil, err
    }
    // Configure ring
    req := tpacketReq3{
        BlockSize:    uint32(blockSize),
        BlockNr:      uint32(blockCount),
        FrameSize:    uint32(blockSize), // one frame per block for simplicity
        FrameNr:      uint32(blockCount),
        RetireBlkTov: 100, // 100ms timeout
    }
    // setsockopt with the struct as bytes...
    // (actual implementation would use unsafe.Pointer)
    _ = req
    // mmap the ring, poll for blocks, return frames to kernel when done
    return &RingRaw{fd: fd, blockNr: blockCount, blockSz: blockSize}, nil
}
```

This approach:
- Uses only standard Linux syscalls (setsockopt, mmap, ppoll)
- Works on kernel 5.4 (TPACKET_V3 was added in 3.2)
- Needs no kernel headers or module compilation
- Is pure Go (matches `internal/transport/` house style)
- Provides the same frame filtering as the current AF_PACKET path

**Recommendation:** Implement only if the TDMA scheduler or a future time-sync
protocol demonstrates a measured need for <10 μs frame delivery.

---

## 4. Custom EtherType kernel module

### 4.1 Design

A minimal kernel module that registers a protocol handler for EtherType 0x88B5,
providing a character device for fast frame injection/capture.

```c
/* wmesh_ethertype.c — custom protocol handler for EtherType 0x88B5
 *
 * BUILD REQUIREMENT: exact kernel headers for 5.4.213 + matching
 * Module.symvers + aarch64 cross-compiler. CANNOT build today.
 *
 * This module bypasses the socket layer: frames arrive through the
 * kernel's packet dispatch (dev_add_pack) and are delivered to
 * userspace through a character device with a ring buffer. Frames
 * injected from userspace go through dev_queue_xmit, bypassing the
 * AF_PACKET overhead of socket lookup, BPF filtering, and skb clone.
 */

#include <linux/module.h>
#include <linux/kernel.h>
#include <linux/init.h>
#include <linux/netdevice.h>
#include <linux/if_ether.h>
#include <linux/miscdevice.h>
#include <linux/poll.h>
#include <linux/circ_buf.h>
#include <linux/version.h>

#define WMESH_ETHERTYPE  0x88B5
#define WMESH_RING_SIZE  256    /* frames, power of 2 */
#define WMESH_MAX_FRAME  1500

MODULE_LICENSE("GPL");
MODULE_AUTHOR("WantasticMesh");
MODULE_DESCRIPTION("Fast-path EtherType 0x88B5 protocol handler");

struct wmesh_frame {
    int            ifindex;
    unsigned char  src[ETH_ALEN];
    u16            len;
    unsigned char  data[WMESH_MAX_FRAME];
};

static struct {
    struct wmesh_frame  ring[WMESH_RING_SIZE];
    unsigned int        head;  /* producer (softirq) */
    unsigned int        tail;  /* consumer (userspace) */
    spinlock_t          lock;
    wait_queue_head_t   wq;
} wmesh_rx;

static int wmesh_rcv(struct sk_buff *skb, struct net_device *dev,
                     struct packet_type *pt, struct net_device *orig_dev)
{
    unsigned int head, next;
    struct wmesh_frame *f;

    if (skb->len > WMESH_MAX_FRAME)
        goto drop;

    spin_lock(&wmesh_rx.lock);
    head = wmesh_rx.head;
    next = (head + 1) & (WMESH_RING_SIZE - 1);
    if (next == wmesh_rx.tail) {
        /* ring full, drop oldest */
        wmesh_rx.tail = (wmesh_rx.tail + 1) & (WMESH_RING_SIZE - 1);
    }
    f = &wmesh_rx.ring[head];
    f->ifindex = dev->ifindex;
    memcpy(f->src, eth_hdr(skb)->h_source, ETH_ALEN);
    f->len = skb->len;
    skb_copy_bits(skb, 0, f->data, skb->len);
    wmesh_rx.head = next;
    spin_unlock(&wmesh_rx.lock);

    wake_up_interruptible(&wmesh_rx.wq);
drop:
    kfree_skb(skb);
    return NET_RX_SUCCESS;
}

static struct packet_type wmesh_ptype = {
    .type = cpu_to_be16(WMESH_ETHERTYPE),
    .func = wmesh_rcv,
};

/* Character device: read returns one frame, write injects one frame */
static ssize_t wmesh_cdev_read(struct file *fp, char __user *buf,
                               size_t count, loff_t *off)
{
    struct wmesh_frame *f;
    size_t need;

    if (wmesh_rx.head == wmesh_rx.tail) {
        if (fp->f_flags & O_NONBLOCK)
            return -EAGAIN;
        if (wait_event_interruptible(wmesh_rx.wq,
                wmesh_rx.head != wmesh_rx.tail))
            return -ERESTARTSYS;
    }

    /* spin_lock_bh: wmesh_rcv runs in softirq, this runs in process
     * context — _bh disables softirqs to prevent deadlock. */
    spin_lock_bh(&wmesh_rx.lock);
    if (wmesh_rx.head == wmesh_rx.tail) {
        spin_unlock_bh(&wmesh_rx.lock);
        return -EAGAIN;
    }
    f = &wmesh_rx.ring[wmesh_rx.tail];
    /* header: ifindex(4) + src_mac(6) + len(2) = 12 bytes */
    need = 12 + f->len;
    if (count < need) {
        spin_unlock_bh(&wmesh_rx.lock);
        return -EMSGSIZE;
    }
    /* Production: copy_to_user(buf, header + payload) here.
     * Elided in this sketch — the Go Recv() below shows the
     * userspace parsing assuming the header is present. */
    wmesh_rx.tail = (wmesh_rx.tail + 1) & (WMESH_RING_SIZE - 1);
    spin_unlock_bh(&wmesh_rx.lock);

    return need;
}

static unsigned int wmesh_cdev_poll(struct file *fp,
                                    struct poll_table_struct *wait)
{
    unsigned int mask = POLLOUT | POLLWRNORM;
    poll_wait(fp, &wmesh_rx.wq, wait);
    if (wmesh_rx.head != wmesh_rx.tail)
        mask |= POLLIN | POLLRDNORM;
    return mask;
}

static const struct file_operations wmesh_cdev_fops = {
    .owner  = THIS_MODULE,
    .read   = wmesh_cdev_read,
    .poll   = wmesh_cdev_poll,
    /* .write for TX injection would use dev_queue_xmit */
};

static struct miscdevice wmesh_cdev = {
    .minor = MISC_DYNAMIC_MINOR,
    .name  = "wmesh",
    .fops  = &wmesh_cdev_fops,
};

static int __init wmesh_init(void)
{
    int ret;
    spin_lock_init(&wmesh_rx.lock);
    init_waitqueue_head(&wmesh_rx.wq);
    wmesh_rx.head = wmesh_rx.tail = 0;

    ret = misc_register(&wmesh_cdev);
    if (ret)
        return ret;
    dev_add_pack(&wmesh_ptype);
    pr_info("wmesh: EtherType 0x%04x handler registered\n",
            WMESH_ETHERTYPE);
    return 0;
}

static void __exit wmesh_exit(void)
{
    dev_remove_pack(&wmesh_ptype);
    misc_deregister(&wmesh_cdev);
    pr_info("wmesh: unregistered\n");
}

module_init(wmesh_init);
module_exit(wmesh_exit);
```

Go userspace binding (pure syscall, no CGo):

```go
// internal/transport/chardev_linux.go — character device client

const wmeshDevPath = "/dev/wmesh"

type CharDev struct {
    fd int
}

func OpenCharDev() (*CharDev, error) {
    fd, err := syscall.Open(wmeshDevPath, syscall.O_RDWR|syscall.O_NONBLOCK, 0)
    if err != nil {
        return nil, fmt.Errorf("open %s: %w", wmeshDevPath, err)
    }
    return &CharDev{fd: fd}, nil
}

func (c *CharDev) Fd() int { return c.fd }

func (c *CharDev) Recv(buf []byte) (n int, from Addr, errno syscall.Errno) {
    r1, _, e := syscall.Syscall(syscall.SYS_READ,
        uintptr(c.fd), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
    if e != 0 {
        return 0, Addr{}, e
    }
    // Parse header: ifindex(4) + src_mac(6) + len(2)
    if r1 < 12 {
        return 0, Addr{}, syscall.EMSGSIZE
    }
    from.Ifindex = int32(buf[0]) | int32(buf[1])<<8 |
                   int32(buf[2])<<16 | int32(buf[3])<<24
    copy(from.MAC[:], buf[4:10])
    payloadLen := int(buf[10]) | int(buf[11])<<8
    copy(buf, buf[12:12+payloadLen])
    return payloadLen, from, 0
}
```

### 4.2 Risk assessment

| Risk | Severity | Mitigation |
|---|---|---|
| No kernel headers available | **Blocking** | Obtain QSDK build tree or extract from device |
| vermagic mismatch crashes kernel | **Critical** | Exact `.config` + `Module.symvers` required |
| Module bug on live AP = outage | **Critical** | Test on idle device first; `rmmod` recovery |
| Cross-kernel portability (5.4 → 5.15 → 6.1) | High | `#if LINUX_VERSION_CODE` guards; test per kernel |
| NSS/PPE offload bypasses host CPU for data | Medium | Control frames (0x88B5) still hit host CPU |
| No measurable latency benefit (see §3.2) | Medium | Only build if a measured gap is proven |

---

## 5. Custom WMESH genetlink family

### 5.1 What it can and cannot do

An out-of-tree module has access to:

**CAN do (kernel exports):**
- `genl_register_family()` — register a custom `WMESH` genetlink family
- `dev_add_pack()` — tap EtherType 0x88B5 in the kernel RX path
- `register_netdevice_notifier()` — interface up/down/address changes
- `nf_register_net_hook()` — netfilter hooks for bridge/forward path
- `genl_notify()` / `genlmsg_multicast()` — push events to userspace

**CANNOT do (not exported, proprietary, or would fight hostapd):**
- Tap cfg80211 station association events (internal to qca-wifi driver)
- Send 802.11v BTM Request frames (`cfg80211_mlme_mgmt_tx` not exported)
- Trigger CSA (hostapd owns beacon state; direct nl80211 `CHANNEL_SWITCH` conflicts)
- Access WMI firmware events (proprietary interface inside `umac.ko`)
- Hook the driver TX/RX path for frame prioritization (no mac80211)

**Conclusion:** Most of what section 3 of the task asks for is better served by
existing userspace paths (nl80211 multicast + hostapd events). The module adds
value only for fast EtherType delivery and kernel-initiated topology events.

### 5.2 What already works from pure Go userspace

The capabilities the genl family was supposed to provide already exist through
standard Linux interfaces, all now implemented in wmeshd:

| Capability | Userspace path | Status |
|---|---|---|
| Station association events | nl80211 `mlme` multicast group: `CmdNewStation` (19), `CmdDelStation` (20) | ✅ `internal/nl80211/` `EventListener` |
| Channel switch notification | nl80211 multicast: `CmdChSwitchNotify` (88) | ✅ Same `EventListener` |
| DFS radar detection | nl80211 multicast: `CmdRadarDetect` (94) | ✅ Same `EventListener` |
| Station metrics | `NL80211_CMD_GET_STATION` (17) dump or doit | ✅ `internal/nl80211/client_linux.go` |
| Survey / channel utilization | `NL80211_CMD_GET_SURVEY` (50) | ✅ `internal/nl80211/client_linux.go` |
| Client steering (BTM) | hostapd `BSS_TM_REQ <sta> <options>` | ✅ `internal/steering/` |
| Vendor IE in beacons | hostapd `SET vendor_elements` + `UPDATE_BEACON` | ✅ `internal/vendorie/` |
| CSA | hostapd `CHAN_SWITCH` | ✅ `internal/hostapd/hostapd.go` |
| Station connect/disconnect | hostapd `ATTACH` → `AP-STA-CONNECTED` / `AP-STA-DISCONNECTED` | ✅ `internal/hostapd/` `Listener` |
| DFS events | hostapd `ATTACH` → `DFS-RADAR-DETECTED` / `DFS-CAC-COMPLETED` / `DFS-NOP-FINISHED` | ✅ `internal/hostapd/` `Listener` |

**QCA quirk caveat:** On the proprietary qca-wifi driver, nl80211 station
*dump* returns empty for AP/STA vaps (confirmed in `roles.go` lines 169-171 —
"QCA dumps are empty"). `NL80211_CMD_NEW_STATION` multicast events may also be
unreliable. The hostapd event stream (`AP-STA-CONNECTED`) is the safe path on
this hardware, as hostapd always knows its associated clients.

### 5.3 Module sketch (for when headers become available)

```c
/* wmesh_genl.c — WantasticMesh genetlink family
 *
 * Registers family "WMESH" with commands for topology events and
 * fast frame delivery. Modeled after emesh-sp.ko's pattern.
 */

#include <linux/module.h>
#include <linux/genetlink.h>
#include <linux/netdevice.h>
#include <linux/version.h>

MODULE_LICENSE("GPL");
MODULE_AUTHOR("WantasticMesh");
MODULE_DESCRIPTION("WantasticMesh genetlink control family");

/* Family and command IDs */
enum {
    WMESH_CMD_UNSPEC,
    WMESH_CMD_GET_TOPO,       /* dump: return current neighbors */
    WMESH_CMD_FRAME_RX,       /* multicast: a 0x88B5 frame arrived */
    WMESH_CMD_FRAME_TX,       /* doit: inject a 0x88B5 frame */
    WMESH_CMD_IFACE_EVENT,    /* multicast: interface up/down */
    __WMESH_CMD_MAX,
};

enum {
    WMESH_ATTR_UNSPEC,
    WMESH_ATTR_IFINDEX,       /* u32: interface index */
    WMESH_ATTR_MAC,           /* 6 bytes: MAC address */
    WMESH_ATTR_FRAME,         /* binary: frame payload */
    WMESH_ATTR_FRAME_LEN,     /* u16: frame length */
    WMESH_ATTR_EVENT_TYPE,    /* u8: event type */
    __WMESH_ATTR_MAX,
};
#define WMESH_ATTR_MAX (__WMESH_ATTR_MAX - 1)

/* Attribute policy */
static const struct nla_policy wmesh_policy[WMESH_ATTR_MAX + 1] = {
    [WMESH_ATTR_IFINDEX]    = { .type = NLA_U32 },
    [WMESH_ATTR_MAC]        = { .len = ETH_ALEN },
    [WMESH_ATTR_FRAME]      = { .type = NLA_BINARY, .len = 1500 },
    [WMESH_ATTR_FRAME_LEN]  = { .type = NLA_U16 },
    [WMESH_ATTR_EVENT_TYPE] = { .type = NLA_U8 },
};

/* Multicast group for async events */
static const struct genl_multicast_group wmesh_mcgrps[] = {
    { .name = "events" },
};

/* Command handlers */
static int wmesh_cmd_frame_tx(struct sk_buff *skb, struct genl_info *info)
{
    /* Inject a frame on the specified interface via dev_queue_xmit */
    struct net_device *dev;
    struct sk_buff *txskb;
    u32 ifindex;
    void *frame_data;
    u16 frame_len;

    if (!info->attrs[WMESH_ATTR_IFINDEX] ||
        !info->attrs[WMESH_ATTR_FRAME] ||
        !info->attrs[WMESH_ATTR_FRAME_LEN])
        return -EINVAL;

    ifindex = nla_get_u32(info->attrs[WMESH_ATTR_IFINDEX]);
    frame_data = nla_data(info->attrs[WMESH_ATTR_FRAME]);
    frame_len = nla_get_u16(info->attrs[WMESH_ATTR_FRAME_LEN]);

    dev = dev_get_by_index(genl_info_net(info), ifindex);
    if (!dev)
        return -ENODEV;

    if (!info->attrs[WMESH_ATTR_MAC])
        return -EINVAL;

    txskb = alloc_skb(ETH_HLEN + frame_len, GFP_KERNEL);
    if (!txskb) {
        dev_put(dev);
        return -ENOMEM;
    }
    skb_reserve(txskb, ETH_HLEN);
    skb_put_data(txskb, frame_data, frame_len);
    txskb->dev = dev;
    txskb->protocol = htons(0x88B5);
    /* Build the Ethernet header (dst from WMESH_ATTR_MAC) */
    dev_hard_header(txskb, dev, 0x88B5,
                    nla_data(info->attrs[WMESH_ATTR_MAC]),
                    dev->dev_addr, frame_len);

    dev_queue_xmit(txskb);
    dev_put(dev);
    return 0;
}

static const struct genl_ops wmesh_ops[] = {
    {
        .cmd    = WMESH_CMD_FRAME_TX,
        .doit   = wmesh_cmd_frame_tx,
        .flags  = GENL_ADMIN_PERM,
    },
};

/* Family registration — builds on 5.4, 5.15, and 6.1.
 *
 * ABI timeline:
 *   5.2+   .policy is family-level (moved FROM per-op TO family)
 *   5.10+  .small_ops added (lighter ops struct); full .ops still works
 *   6.1+   .resv_start_op required (validation of future command numbers)
 *
 * We use .ops/.n_ops (not .small_ops) so the module builds on 5.4 without
 * ifdefs for the ops struct. Only .resv_start_op needs a version guard.
 */
static struct genl_family wmesh_family = {
    .name       = "WMESH",
    .version    = 1,
    .maxattr    = WMESH_ATTR_MAX,
    .policy     = wmesh_policy,  /* family-level since 5.2 */
#if LINUX_VERSION_CODE >= KERNEL_VERSION(6, 1, 0)
    .resv_start_op = __WMESH_CMD_MAX,
#endif
    .module     = THIS_MODULE,
    .ops        = wmesh_ops,
    .n_ops      = ARRAY_SIZE(wmesh_ops),
    .mcgrps     = wmesh_mcgrps,
    .n_mcgrps   = ARRAY_SIZE(wmesh_mcgrps),
};

/* Netdevice notifier for interface events */
static int wmesh_netdev_event(struct notifier_block *nb,
                              unsigned long event, void *ptr)
{
    struct net_device *dev = netdev_notifier_info_to_dev(ptr);
    /* Multicast an IFACE_EVENT to subscribed userspace clients */
    /* (implementation: allocate skb, fill attrs, genlmsg_multicast) */
    return NOTIFY_OK;
}

static struct notifier_block wmesh_netdev_nb = {
    .notifier_call = wmesh_netdev_event,
};

static int __init wmesh_genl_init(void)
{
    int ret = genl_register_family(&wmesh_family);
    if (ret)
        return ret;
    register_netdevice_notifier(&wmesh_netdev_nb);
    pr_info("wmesh_genl: family registered (id will be assigned)\n");
    return 0;
}

static void __exit wmesh_genl_exit(void)
{
    unregister_netdevice_notifier(&wmesh_netdev_nb);
    genl_unregister_family(&wmesh_family);
}

module_init(wmesh_genl_init);
module_exit(wmesh_genl_exit);
```

Go client for the WMESH family (pure syscall):

```go
// internal/wmeshgenl/client_linux.go

const familyName = "WMESH"

// Resolve discovers the WMESH family ID via CTRL_CMD_GETFAMILY,
// exactly as internal/nl80211 resolves "nl80211". The same
// netlink framing (genlmsg_put → sendto → recvfrom → parse)
// applies; the only difference is the family name string.
func Resolve(conn *genlConn) (familyID uint16, mcGroupID uint32, err error) {
    // Uses the same pattern as radio.LinuxFamilyResolver.Resolve
    // with family name "WMESH" instead of "nl80211".
    // The multicast group "events" ID is extracted from
    // CTRL_ATTR_MCAST_GROUPS in the resolution reply.
    return
}

// SubscribeEvents joins the WMESH "events" multicast group so the
// client receives FRAME_RX and IFACE_EVENT notifications.
func SubscribeEvents(fd int, groupID uint32) error {
    // SOL_NETLINK=270, NETLINK_ADD_MEMBERSHIP=1
    return syscall.SetsockoptInt(fd, 270, 1, int(groupID))
}
```

---

## 6. nl80211 extensions for mesh operations

### 6.1 Standard nl80211 commands wmeshd needs

These are the standard nl80211 command numbers from
`include/uapi/linux/nl80211.h`. Commands already implemented in the codebase
are marked.

| Command | Number | Purpose | Status |
|---|---|---|---|
| `NL80211_CMD_GET_WIPHY` | 1 | Radio capabilities, band/channel info | **Implemented** (`radio/probe_linux.go`) |
| `NL80211_CMD_NEW_INTERFACE` | 7 | Create STA/mesh vdev | **Implemented** (`nl80211/client_linux.go`) |
| `NL80211_CMD_DEL_INTERFACE` | 8 | Delete vdev | **Implemented** (`nl80211/client_linux.go`) |
| `NL80211_CMD_GET_INTERFACE` | 5 | Operating channel, MLD state | **Implemented** (`radio/probe_linux.go`, `actuator_linux.go`) |
| `NL80211_CMD_GET_STATION` | 17 | Per-peer RSSI, bitrate, counters | **Implemented** (`nl80211/client_linux.go`) |
| `NL80211_CMD_SET_STATION` | 18 | Set airtime weight | See §6.5 — `wire.go` uses 16 |
| `NL80211_CMD_NEW_STATION` | 19 | Multicast: station associated | ✅ `EventListener` (`CmdNewStation`) |
| `NL80211_CMD_DEL_STATION` | 20 | Multicast: station disassociated | ✅ `EventListener` (`CmdDelStation`) |
| `NL80211_CMD_GET_SURVEY` | 50 | Channel utilization, noise floor | **Implemented** (`nl80211/client_linux.go`) |
| `NL80211_CMD_FRAME` | 59 | Send raw management frame (BTM, etc.) | ✅ `SendFrame` + `RegisterFrame` |
| `NL80211_CMD_FRAME_TX_STATUS` | 60 | TX completion for CMD_FRAME | Received via `EventListener` |
| `NL80211_CMD_SET_POWER_SAVE` | 61 | Disable power save on backhaul STA | **Implemented** (`nl80211/client_linux.go`) |
| `NL80211_CMD_CH_SWITCH_NOTIFY` | 88 | Multicast: channel switch completed | ✅ `EventListener` (`CmdChSwitchNotify`) |
| `NL80211_CMD_RADAR_DETECT` | 94 | Multicast: DFS radar detected | ✅ `EventListener` (`CmdRadarDetect`) |
| `NL80211_CMD_CHANNEL_SWITCH` | 102 | Trigger CSA (conflicts with hostapd) | Not recommended |
| `NL80211_CMD_VENDOR` | 103 | QCA vendor commands | ✅ `VendorCmd` (see §6.2) |
| `NL80211_CMD_SET_WIPHY` | 2 | Set TX power | **Implemented** (`radio/actuator_linux.go`) |

### 6.2 QCA vendor commands

From `research/NL80211-VENDOR-MAP.md`, QCA vendor commands use:

```
NL80211_CMD_VENDOR (103)
  NL80211_ATTR_VENDOR_ID = 0x001374  (QCA_NL80211_VENDOR_ID)
  NL80211_ATTR_VENDOR_SUBCMD = <subcmd>
  NL80211_ATTR_VENDOR_DATA = <nested attrs>
```

Recovered vendor subcmd IDs:
- `0x4a` (74): Generic command (station info, channel info, stats)
- `0xc8` (200): Get/set param (frequency, channel width, ACS state)
- `0xce` (206): Special-case generic

**Decision point:** Implementing QCA vendor commands from pure Go would let
wmeshd read telemetry that the standard nl80211 path does not expose on this
driver (noise floor, ACS state, OBSS utilization, per-station advanced stats).
However, the inner `VENDOR_DATA` attribute tree layout is not fully recovered
from `libwifisoncfg.so` (see NL80211-VENDOR-MAP.md §4). Confirm from the
external `wifi_cfg80211_send_*` library or public QSDK headers before
implementing.

### 6.3 Client steering via BTM — ✅ Implemented

Implemented in `internal/steering/`. 802.11v BSS Transition Management (BTM)
Request is the standard steering mechanism. Two paths:

**Path A — hostapd (recommended, works today):**
```
BSS_TM_REQ <sta_mac> neighbor=<target_bssid>,0x0000,<oper_class>,<channel>,<phy_type> disassoc_imminent=1 disassoc_timer=5
```
Via `internal/hostapd/hostapd.go`:
```go
cmd := fmt.Sprintf("BSS_TM_REQ %s neighbor=%s,0x0000,%d,%d,%d disassoc_imminent=1",
    formatMAC(staMac), formatMAC(targetBSSID), operClass, channel, phyType)
reply, err := conn.Request(cmd, 3*time.Second)
```

**Path B — NL80211_CMD_FRAME (fallback, more complex):**
Requires building the 802.11 action frame (category 10, action 7) manually and
sending via nl80211 CMD_FRAME (59). The frame body is an 802.11v BTM Request
with neighbor report subelements. This is lower level and harder to get right,
but would work without hostapd for future 802.11s mesh-point interfaces.

**Recommendation:** Use hostapd BSS_TM_REQ first. It handles frame building,
dialog token management, and retry. Fall back to NL80211_CMD_FRAME only for
interfaces not managed by hostapd (e.g. runtime 802.11s mesh vdevs).

### 6.4 Subscribing to nl80211 multicast events — ✅ Implemented

Implemented in `internal/nl80211/client_linux.go` as `EventListener`. The
`resolveFamily` now extracts `CTRL_ATTR_MCAST_GROUPS` and
`OpenEventListener("mlme", "scan", "regulatory")` subscribes via
`setsockopt(SOL_NETLINK, NETLINK_ADD_MEMBERSHIP)`. The groups
are discovered from `CTRL_ATTR_MCAST_GROUPS` in the family resolution reply.

Standard nl80211 multicast groups:
- `mlme` — `NEW_STATION`, `DEL_STATION`, `FRAME_TX_STATUS`
- `scan` — scan results
- `config` — interface/regulatory changes
- `vendor` — QCA vendor events

```go
// Join a multicast group on an existing netlink socket.
// SOL_NETLINK = 270, NETLINK_ADD_MEMBERSHIP = 1
func joinMulticast(fd int, groupID int) error {
    return syscall.SetsockoptInt(fd, 270, 1, groupID)
}
```

After joining, the event loop (`ppoll` on the netlink fd) receives unsolicited
messages. The existing `internal/nl80211/wire.go` parsing infrastructure handles
these — the message carries the command number in the genl header, so
`NL80211_CMD_NEW_STATION` (19) vs `NL80211_CMD_CH_SWITCH_NOTIFY` (88) are
distinguished by the same `m.cmd` field.

### 6.5 Finding: `wire.go` SET_STATION command number

**Verified against `include/uapi/linux/nl80211.h` v5.4** (fetched from
`raw.githubusercontent.com/torvalds/linux/v5.4/...`):

`internal/nl80211/wire.go` line 31 defines:

```go
nl80211CmdSetSta    = 16
nl80211CmdGetSta    = 17
```

The correct values from the kernel header are:

```
NL80211_CMD_STOP_AP     = 16   (alias: NL80211_CMD_DEL_BEACON)
NL80211_CMD_GET_STATION = 17   ← correct in wire.go
NL80211_CMD_SET_STATION = 18   ← wire.go says 16 (STOP_AP)
```

The `NL80211_CMD_NEW_BEACON` and `NL80211_CMD_DEL_BEACON` aliases use
`= NL80211_CMD_START_AP` / `= NL80211_CMD_STOP_AP` syntax, which in C enum
semantics does not increment the counter. Therefore STOP_AP = 16 and
GET_STATION = 17 (START_AP + 2, not + 3).

**Impact:** `SetStationAirtimeWeight` (used by the TDMA manager when
`WMESH_TDMA_ENABLE=1`) sends command 16 (`STOP_AP`) with station attributes.
The kernel would likely return an error. The TDMA manager handles errors with
a 30-second backoff, so this would not crash but would silently fail to program
airtime weights. DEVICE EXECUTION IS PENDING — this code path has not been
tested on hardware.

Additionally, `NL80211_ATTR_AIRTIME_WEIGHT` was defined as 273 in `wire.go`.
A C program compiled against the vendored `internal/nlwifi/legacy-cgo/nl80211.h`
prints `NL80211_ATTR_AIRTIME_WEIGHT = 274` (273 is `NL80211_ATTR_PEER_MEASUREMENTS`);
`wire.go` now uses 274. The same check found `NL80211_CMD_REGISTER_FRAME = 58`
(was 56, `CANCEL_REMAIN_ON_CHANNEL`) and `NL80211_ATTR_FRAME_MATCH = 91` (was
75, `WPA_VERSIONS`); both are fixed.

**This is a research finding only. No code changes are made in this document.**

---

## 7. eBPF/XDP assessment

### 7.1 XDP on qca-wifi: not viable

XDP requires driver-native support (`ndo_bpf` callback in `struct
net_device_ops`). The proprietary `wifi_3_0.ko` / `umac.ko` driver does not
implement this callback. Generic (skb-mode) XDP is available but runs after the
normal receive path, providing no latency advantage over AF_PACKET.

| XDP mode | Available? | Latency | Notes |
|---|---|---|---|
| Driver-native | **No** | N/A | qca-wifi has no `ndo_bpf` |
| Generic (skb) | Yes | ~15-30 μs | No advantage over AF_PACKET |
| Offload (NIC) | **No** | N/A | IPQ has no XDP offload |

### 7.2 TC-BPF for egress prioritization

TC-BPF (traffic control with BPF classifiers) could prioritize WantasticMesh
control frames to `AC_VO` on egress. However:

- On qca-wifi, NSS/PPE hardware offload may bypass TC on bridge ports for
  data-plane traffic. Control frames (EtherType 0x88B5) still traverse the
  host CPU path and would see the TC program.
- Kernel 5.4 has TC-BPF support, but the vendor kernel config may not enable
  `CONFIG_NET_CLS_BPF`.
- Building BPF programs requires `clang` targeting the kernel's BPF backend,
  and 5.4 vendor kernels lack BTF (BPF Type Format), so CO-RE (compile-once,
  run-everywhere) is not available. The BPF program must be compiled against
  exact kernel headers — the same toolchain problem as a kernel module.

### 7.3 Go eBPF integration

The `github.com/cilium/ebpf` library is the standard Go eBPF library. Using it
would introduce the **first external dependency** in the project (`go.mod` is
currently 30 bytes with zero dependencies). It also does **not build under
TinyGo**, which is relevant if the daemon returns to a TinyGo build (noted in
`research/DEVICE-BASELINE.md` and `addr.go`).

**Decision for the user:** adopting `cilium/ebpf` is a project-direction choice
(zero-dependency policy vs eBPF capability). If chosen, the eBPF programs
themselves must still be compiled with `clang` against exact kernel headers.

### 7.4 Verdict

eBPF/XDP provides no practical advantage for the current transport workload on
this hardware. It adds toolchain complexity (clang, kernel headers) without a
measurable gain. **Not recommended.**

---

## 8. Branding and identification

### 8.1 Multicast MAC (already in use)

```
03:57:4d:53:48:01
│  └──┴──┴──┘
│    "WMSH" in hex
└─ locally administered + multicast bit
```

Defined in `roles.go` line 38: `var meshGroup = [6]byte{0x03, 0x57, 0x4d, 0x53, 0x48, 0x01}`.
This is correct per IEEE: bit 0 of byte 0 = multicast, bit 1 = locally
administered. No OUI registration needed.

### 8.2 Vendor-specific Information Element (IE) — ✅ Implemented

Implemented in `internal/vendorie/`. A vendor IE in beacons and probe
responses identifies WantasticMesh APs to each other and to any client that
inspects IEs. Format:

```
Tag: 221 (Vendor Specific)
Length: variable
OUI: 03:57:4D (locally-administered, matches mesh group bytes 1-3)
OUI Type: 01
Data:
  Byte 0: version (0x01)
  Byte 1: role (0x01 = controller, 0x02 = agent)
  Byte 2-9: network ID (8 bytes, from -net flag)
  Byte 10-11: mesh protocol version (uint16 LE)
  Byte 12: capabilities bitfield
    bit 0: backhaul available
    bit 1: MLO capable
    bit 2: 6 GHz capable
    bit 3-7: reserved
```

Total IE length: 4 (OUI + type) + 13 (data) = 17 bytes, well within the
255-byte IE limit and the beacon's available space.

### 8.3 hostapd configuration for vendor IE

hostapd supports `vendor_elements=` in its config file and via the control
socket. The IE is specified as a hex-encoded TLV.

**Static config (in hostapd.conf):**
```
vendor_elements=dd1103574d0101010000000000000000010000
#               ^^ ^^ ^^^^^^^^ ^^ ^^ ^^^^^^^^^^^^^^^^ ^^^^ ^^
#               tag len OUI+type ver role  netid(8B)   proto caps
```

**Runtime via hostapd_cli:**
```sh
hostapd_cli -i ath0 set vendor_elements dd1103574d0101010000000000000000010000
hostapd_cli -i ath0 update_beacon
```

**Runtime via wmeshd's hostapd.Conn:**
```go
ie := buildVendorIE(network, role, capabilities)
hex := fmt.Sprintf("%x", ie)
_, err := conn.Request("SET vendor_elements "+hex, 2*time.Second)
if err == nil {
    _, err = conn.Request("UPDATE_BEACON", 2*time.Second)
}
```

This requires no kernel module. It works with the existing hostapd installation.

### 8.4 LLDP/CDP-like discovery

The existing multicast announce on EtherType 0x88B5 already serves this
purpose: each agent sends periodic announces containing its node ID, network
ID, boot sequence, and capability summary. The controller discovers agents
from these announces. This is functionally equivalent to LLDP/CDP but
purpose-built for the mesh.

An additional LLDP-format frame is unnecessary. If interoperability with LLDP
monitoring tools is desired, wmeshd could emit standard LLDP frames
(EtherType 0x88CC) with WantasticMesh identity in a vendor-specific TLV, but
this is not needed for mesh operation.

---

## 9. OpenWrt kernel module package template

### 9.1 Makefile

```makefile
# package/kernel/wmesh-kmod/Makefile
#
# OpenWrt / QSDK package for the WantasticMesh kernel modules.
# Build: make package/wmesh-kmod/compile V=s
# Install: opkg install wmesh-kmod_*.ipk

include $(TOPDIR)/rules.mk

PKG_NAME:=wmesh-kmod
PKG_VERSION:=0.1.0
PKG_RELEASE:=1
PKG_LICENSE:=GPL-2.0

include $(INCLUDE_DIR)/kernel.mk
include $(INCLUDE_DIR)/package.mk

# --- wmesh-ethertype module ---
define KernelPackage/wmesh-ethertype
  SUBMENU:=Network Support
  TITLE:=WantasticMesh EtherType 0x88B5 fast path
  FILES:=$(PKG_BUILD_DIR)/wmesh_ethertype.ko
  AUTOLOAD:=$(call AutoLoad,90,wmesh_ethertype)
  DEPENDS:=
endef

define KernelPackage/wmesh-ethertype/description
  Kernel protocol handler for WantasticMesh control frames
  (EtherType 0x88B5). Provides /dev/wmesh character device
  for low-latency frame injection and capture.
endef

# --- wmesh-genl module ---
define KernelPackage/wmesh-genl
  SUBMENU:=Network Support
  TITLE:=WantasticMesh genetlink control family
  FILES:=$(PKG_BUILD_DIR)/wmesh_genl.ko
  AUTOLOAD:=$(call AutoLoad,91,wmesh_genl)
endef

define KernelPackage/wmesh-genl/description
  Registers the WMESH generic netlink family for fast topology
  events and kernel-initiated control notifications.
endef

define Build/Compile
	$(MAKE) -C "$(LINUX_DIR)" \
		$(KERNEL_MAKE_FLAGS) \
		M="$(PKG_BUILD_DIR)" \
		modules
endef

$(eval $(call KernelPackage,wmesh-ethertype))
$(eval $(call KernelPackage,wmesh-genl))
```

### 9.2 Kbuild file

```makefile
# package/kernel/wmesh-kmod/src/Makefile (Kbuild)
obj-m += wmesh_ethertype.o
obj-m += wmesh_genl.o
```

### 9.3 Cross-compilation notes

The build runs inside the QSDK/OpenWrt build system, which provides:
- `$(LINUX_DIR)` pointing to the configured kernel source tree
- `$(KERNEL_MAKE_FLAGS)` including `ARCH=arm64`, `CROSS_COMPILE=aarch64-openwrt-linux-musl-`
- `$(PKG_BUILD_DIR)` for the module sources
- Automatic `vermagic` matching via the kernel's `.config`

**Without the QSDK build tree, this Makefile cannot run.** The standalone
alternative is:

```sh
# Manual cross-compilation (requires extracted kernel headers)
make -C /path/to/kernel/headers \
    ARCH=arm64 \
    CROSS_COMPILE=aarch64-openwrt-linux-musl- \
    M=/path/to/wmesh-kmod/src \
    modules
```

### 9.4 Boot-time loading

The `AUTOLOAD` macro in the OpenWrt Makefile generates a file in
`/etc/modules.d/90-wmesh-ethertype` containing the module name. OpenWrt's init
system loads it automatically at boot.

For manual installation outside opkg:

```sh
# /etc/init.d/wmesh-kmod
#!/bin/sh /etc/rc.common
START=89  # before wmeshd (START=99)
STOP=11   # after wmeshd (STOP=10)

start() {
    insmod /lib/modules/$(uname -r)/wmesh_ethertype.ko 2>/dev/null
    insmod /lib/modules/$(uname -r)/wmesh_genl.ko 2>/dev/null
}

stop() {
    rmmod wmesh_genl 2>/dev/null
    rmmod wmesh_ethertype 2>/dev/null
}
```

---

## 10. Risk assessment

### 10.1 Risk matrix

| Risk | Likelihood | Impact | Mitigation |
|---|---|---|---|
| Kernel headers unavailable | **High** | **Blocking** — cannot build any module | Obtain QSDK build tree from vendor; extract from device |
| Module crashes live AP | Medium | **Critical** — service outage | Test on idle device; `rmmod` fallback; keep AF_PACKET path as default |
| vermagic mismatch | High (without exact headers) | **Blocking** — module refuses to load | Exact `.config` + `Module.symvers` required |
| Cross-kernel breakage (5.4 → 6.1) | Medium | High — requires rewrite/rebuild | Version guards in module; separate `.ko` per kernel |
| NSS/PPE offload changes frame path | Low | Medium — control frames still on host CPU | Verify 0x88B5 reaches host after PPE changes |
| External dependency (cilium/ebpf) | N/A | Policy change — first dependency in go.mod | User decision; defer |
| Proprietary driver ABI change | Medium | High — vendor cmds stop working | Capability-gate all vendor paths |

### 10.2 What ARCHITECTURE.md already says

From `research/ARCHITECTURE.md` section "Boundaries":

> **Kernel:** existing kernel/driver/firmware performs radio and fast-path work.
> New kernel code is a last resort, not a place to put mesh policy.

This research confirms that guidance. The existing userspace paths (AF_PACKET,
nl80211 standard commands, hostapd control sockets) cover the daemon's needs
without kernel code. The cases where a kernel module adds value (sub-5 μs frame
delivery, kernel-initiated events) are either not needed at current tick rates
or achievable through nl80211 multicast subscriptions.

---

## 11. Phased plan

### Phase 1 — Pure userspace (no kernel code, no new dependencies) ✅ DONE

**Implemented** in commit `766fcce` on `feat/status-json`. All four subsystems
are tested (72 new tests total) and cross-compile cleanly for `linux/arm64`.

1. **nl80211 multicast subscription** — `internal/nl80211/client_linux.go`:
   `EventListener` opens a dedicated generic-netlink socket, resolves group IDs
   from `CTRL_ATTR_MCAST_GROUPS`, subscribes via `setsockopt(SOL_NETLINK,
   NETLINK_ADD_MEMBERSHIP)` to `mlme`, `scan`, `regulatory`. Events parsed into
   `Event{Cmd, Ifindex, MAC, FreqMHz, Attrs}`. Exported command constants:
   `CmdNewStation=19`, `CmdDelStation=20`, `CmdDisconnect=48`,
   `CmdChSwitchNotify=88`, `CmdRadarDetect=94` (verified against v5.4 enum).
   Non-linux stub in `client_other.go`. **12 tests** (5 new + 7 existing).

2. **Hostapd event listener** — `internal/hostapd/events.go` + `listener.go`:
   Typed parsers for `AP-STA-CONNECTED`/`AP-STA-DISCONNECTED` → `StaEvent{MAC}`,
   `AP-CSA-FINISHED` → `CSAEvent{Freq, Channel}`, `DFS-*` → `DFSEvent{Freq}`.
   `EventHandler` interface. `Listener` wraps `Conn` with persistent ATTACH,
   drains stashed events, exposes fd for ppoll. Non-linux stub in
   `events_other.go`. **12 new tests**.

3. **Vendor IE injection** — `internal/vendorie/`:
   `Build(role, networkID, caps) → []byte` (19-byte IE: tag + length + OUI
   `03:57:4D` + type `0x01` + version + role + 8-byte networkID + protocol
   version + capability flags). `Parse` round-trips. `Hex` for hostapd's
   `vendor_elements` format. `Inject`/`Clear` via hostapd `SET vendor_elements`
   + `UPDATE_BEACON`. Non-linux stubs. **34 new tests**.

4. **BSS_TM_REQ steering** — `internal/steering/`:
   `Request.Command()` builds `BSS_TM_REQ <mac> neighbor=<bssid>,0x0000,
   <oper_class>,<chan>,<phy> [disassoc_imminent=1 disassoc_timer=<n>]
   [abridged=1]`. `OperatingClass(freqMHz, widthMHz)` and `PhyType(freqMHz)`
   helpers. `Steer(conn, req)` sends via hostapd. Non-linux stub. **14 new tests**.

### Phase 2 — Pure userspace optimizations ✅ DONE

**Implemented** alongside Phase 1. All cross-compile cleanly for `linux/arm64`.

5. **TPACKET_V3 mmap ring** — `internal/transport/ring_linux.go` + `ring.go`:
   `OpenRing(ifname, ethertype, blockSize, blockCount)` creates AF_PACKET
   SOCK_RAW socket, sets TPACKET_V3, mmaps the ring, binds to interface.
   `Recv` iterates frames within blocks using atomic status checks.
   10 ms block retire timeout. Non-linux stub. **15 tests, 3 benchmarks**.

6. **NL80211_CMD_FRAME + raw BTM** — `internal/nl80211/client_linux.go` +
   `internal/steering/btmframe.go`:
   `SendFrame(ifindex, freqMHz, buf)` transmits raw 802.11 frames via
   CMD_FRAME (59); freqMHz 0 uses the current channel. `Client.RegisterFrame`
   subscribes to frame subtypes on that client's socket (the registration
   lives only as long as the socket, so there is no one-shot wrapper).
   `BTMFrame(dialogToken, reqMode, disassocTimer, validityInterval, neighbors)`
   builds 802.11v BSS Transition Management Request action frame body;
   `BTMActionFrame(ownMAC, staMAC, dialogToken, req)` adds the MAC header
   with SA/BSSID = ownMAC (cfg80211 rejects any other SA).
   `SteerRaw(ifindex, freqMHz, ownMAC, dialogToken, req)` combines both for
   hostapd-independent steering.
   Non-linux stubs. **5 tests, 1 benchmark**.

7. **QCA vendor commands** — `internal/nl80211/`:
   `VendorCmd(ifindex, vendorID, subcmd, data)` wraps CMD_VENDOR (103).
   Exported constants: `QCAVendorID` (0x001374), subcmd IDs for generic (0x4a),
   get/set param (0xc8), special (0xce). **1 new test**.

8. **CharDev client** — `internal/transport/chardev_linux.go` + `chardev.go`:
   `OpenCharDev()` opens `/dev/wmesh`. `Recv`/`Send` with 12-byte header
   (ifindex + MAC + length). Non-linux stub. **4 tests, 2 benchmarks**.

### Phase 3 — Kernel modules (code written, pending QSDK headers)

**Prerequisites (still blocking build):**
- QSDK build tree or extracted kernel headers for 5.4.213
- Verified `vermagic` match

Go clients and kernel C source are written and committed. OpenWrt package
definitions included. Build requires the prerequisites above.

9. **wmesh_ethertype.ko** — `kernel/wmesh_ethertype/wmesh_ethertype.c`:
   Fast-path EtherType 0x88B5 handler with `/dev/wmesh` character device.
   Ring buffer (configurable via module param), per-open bounce buffer,
   `LL_RESERVED_SPACE` for wifi headroom, `net_xmit_errno` handling.
   Go client: `internal/transport/chardev_linux.go`.
   OpenWrt package: `kernel/wmesh_ethertype/openwrt/`.

10. **wmesh_genl.ko** — `kernel/wmesh_genl/wmesh_genl.c`:
   WMESH genetlink family with EtherType 0x88B5 frame-RX multicast,
   netdevice event multicast, and FRAME_TX injection. `genl_has_listeners`
   early-out avoids skb allocation when nobody is subscribed.
   Go client: `internal/wmeshgenl/` (18 tests, 3 benchmarks).
   OpenWrt package: `kernel/wmesh_genl/openwrt/`.

### Phase 4 — Driver-level integration (future hardware only)

**Prerequisites:**
- Hardware running `ath11k` or `ath12k` (mac80211-based)
- Open-source driver with `ieee80211_ops`

11. **Vendor nl80211 commands.** Register WantasticMesh-specific vendor commands
    in the driver for direct station steering and channel management.

12. **XDP/eBPF.** Only on hardware with driver-native XDP support and a kernel
    with BTF. Not viable on current T2 devices.

---

## 12. Summary of nl80211 command numbers

For reference, standard `include/uapi/linux/nl80211.h` command numbers relevant
to WantasticMesh. Numbers already defined in `internal/nl80211/wire.go` are
marked with a checkmark.

| Constant | Value | In wire.go? |
|---|---|---|
| `NL80211_CMD_GET_WIPHY` | 1 | Yes (via `radio/`) |
| `NL80211_CMD_SET_WIPHY` | 2 | Yes (via `radio/`) |
| `NL80211_CMD_GET_INTERFACE` | 5 | Yes (via `radio/`) |
| `NL80211_CMD_NEW_INTERFACE` | 7 | Yes |
| `NL80211_CMD_DEL_INTERFACE` | 8 | Yes |
| `NL80211_CMD_GET_STATION` | 17 | Yes |
| `NL80211_CMD_SET_STATION` | 18 | **wire.go says 16 — see §6.5** |
| `NL80211_CMD_NEW_STATION` | 19 | No — add for event subscription |
| `NL80211_CMD_DEL_STATION` | 20 | No — add for event subscription |
| `NL80211_CMD_GET_SURVEY` | 50 | Yes |
| `NL80211_CMD_FRAME` | 59 | No — add for BTM fallback |
| `NL80211_CMD_FRAME_TX_STATUS` | 60 | No — add for frame TX tracking |
| `NL80211_CMD_SET_POWER_SAVE` | 61 | Yes |
| `NL80211_CMD_CH_SWITCH_NOTIFY` | 88 | No — add for event subscription |
| `NL80211_CMD_RADAR_DETECT` | 94 | No — add for DFS events |
| `NL80211_CMD_VENDOR` | 103 | No — add for QCA telemetry (Phase 2+) |

nl80211 attribute numbers for new features:

| Constant | Value | Purpose |
|---|---|---|
| `NL80211_ATTR_VENDOR_ID` | 195 | QCA vendor OUI (0x001374) |
| `NL80211_ATTR_VENDOR_SUBCMD` | 196 | Vendor sub-command |
| `NL80211_ATTR_VENDOR_DATA` | 197 | Vendor-specific nested data |
| `NL80211_ATTR_FRAME` | 51 | Management frame body for CMD_FRAME |
| `NL80211_ATTR_FRAME_MATCH` | 75 | Frame type filter for registration |

Netlink socket constants for multicast subscription:

| Constant | Value |
|---|---|
| `SOL_NETLINK` | 270 |
| `NETLINK_ADD_MEMBERSHIP` | 1 |
| `NETLINK_DROP_MEMBERSHIP` | 2 |

---

## 13. Confidence markers

Following the house style from `research/NL80211-VENDOR-MAP.md`:

- **Implemented and tested (Phase 1–2):** nl80211 multicast subscription,
  hostapd event listener, vendor IE injection, BSS_TM_REQ steering (hostapd +
  raw CMD_FRAME), TPACKET_V3 mmap ring, QCA vendor command wrapper, chardev
  client, WMESH genetlink client. All cross-compile for linux/arm64 and pass
  with 326 tests and 22 benchmarks across 22 packages.

- **Code written, pending build (Phase 3):** wmesh_ethertype.ko (EtherType
  0x88B5 fast path, /dev/wmesh chardev) and wmesh_genl.ko (WMESH genetlink
  family). C source and OpenWrt packaging complete; blocked on QSDK kernel
  headers for compilation and vermagic match.

- **High confidence:** AF_PACKET path analysis, nl80211 standard commands,
  hostapd control protocol, vendor IE format, multicast subscription API.
  These are documented Linux ABIs used in production.

- **Medium confidence:** QCA vendor command IDs (recovered from binary, not
  verified on running kernel), kernel module ABI across versions, TPACKET_V3
  latency estimates, XDP status on qca-wifi.

- **Low confidence / PENDING device confirmation:** Module buildability
  (no headers), qca-wifi nl80211 multicast event delivery, vendor
  `VENDOR_DATA` inner attribute layout, NSS/PPE impact on control frames.

- **Not applicable to current hardware:** ath11k/ath12k hooks,
  `ieee80211_ops` callbacks, driver-native XDP, mac80211 TX/RX path hooks.

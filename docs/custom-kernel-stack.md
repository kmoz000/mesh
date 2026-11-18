# WantasticMesh kernel and platform stack

Technical reference for the layers through which `wmeshd` reaches the Linux
kernel and the Wi-Fi platform: the AF_PACKET control transport and its
TPACKET_V3 ring, the nl80211 client and event listener, raw management-frame
transmission, QCA vendor commands, the hostapd event listener, and the two
optional WantasticMesh kernel modules with their generic-netlink and character
device interfaces.

---

## 1. Overview

WantasticMesh runs on the Qualcomm T2 (IPQ9574, Linux 5.4.213) with the
proprietary QCA unified Wi-Fi driver (`wifi_3_0`, `qca_ol`, `umac`) behind a
QCA-patched `cfg80211`. There is no mac80211 and no open driver to extend, so
every interaction with the radio path goes through the standard nl80211 ABI,
cfg80211 vendor commands, or the hostapd and wpa_supplicant control sockets.
The daemon is pure Go with raw syscalls: no cgo, no libnl, no vendor library.

Everything the control plane needs is available from userspace. The kernel
modules are an optional fast path for EtherType `0x88B5` frames and
kernel-originated interface events; the daemon runs fully without them.

| Layer | Package | Kernel interface |
|---|---|---|
| Control transport | `internal/transport` | `AF_PACKET` `SOCK_DGRAM` on EtherType `0x88B5`; optional `TPACKET_V3` mmap ring; optional `/dev/wmesh` |
| Radio inventory, telemetry, vdevs | `internal/nl80211`, `internal/radio` | `NETLINK_GENERIC` → nl80211 (`GET_WIPHY`, `GET_INTERFACE`, `GET_STATION`, `GET_SURVEY`, `NEW_INTERFACE`, `DEL_INTERFACE`, `SET_STATION`, `SET_POWER_SAVE`, `SET_WIPHY`) |
| Radio events | `internal/nl80211` | nl80211 multicast groups `mlme`, `scan`, `regulatory` |
| Management frames | `internal/nl80211`, `internal/steering` | `NL80211_CMD_FRAME`, `NL80211_CMD_REGISTER_FRAME` |
| Vendor commands | `internal/nl80211` | `NL80211_CMD_VENDOR` with the QCA OUI |
| AP control and events | `internal/hostapd` | hostapd control socket (`unixgram`), `ATTACH` event stream |
| Station control | `internal/backhaul` | wpa_supplicant global control socket |
| Kernel fast path | `internal/wmeshgenl`, `internal/transport` | `WMESH` genetlink family (`wmesh_genl.ko`); `/dev/wmesh` (`wmesh_ethertype.ko`) |

---

## 2. Architecture

```
┌──────────────────────────────────────────────────────────────────────┐
│                        wmeshd (Go, raw syscalls)                      │
│  ┌───────────┐ ┌───────────┐ ┌───────────┐ ┌──────────┐ ┌─────────┐ │
│  │ transport │ │  nl80211  │ │  hostapd  │ │ backhaul │ │wmeshgenl│ │
│  │ raw, ring │ │  client,  │ │  conn,    │ │ (wpa_s   │ │ client  │ │
│  │ chardev   │ │  events   │ │  listener │ │  global) │ │         │ │
│  └─────┬─────┘ └─────┬─────┘ └─────┬─────┘ └────┬─────┘ └────┬────┘ │
└────────┼─────────────┼─────────────┼────────────┼────────────┼───────┘
         │             │             │            │            │
   ──────┼─────────────┼─────────────┼────────────┼────────────┼───────
         ▼             ▼             ▼            ▼            ▼
    AF_PACKET      NETLINK_      Unix dgram   Unix dgram   NETLINK_
    SOCK_DGRAM /   GENERIC       /var/run/    /var/run/    GENERIC
    TPACKET_V3     nl80211       hostapd/*    wpa_suppl.   WMESH
    /dev/wmesh                                              family
         │             │             │            │            │
         ▼             ▼             ▼            ▼            ▼
    dev_add_pack   cfg80211     hostapd      wpa_supplicant  wmesh_genl.ko
    (0x88B5)       (QCA)        (QCA fork)   (QCA fork)      wmesh_ethertype.ko
         │             │             │            │            │
         ▼             ▼             ▼            ▼            ▼
    Ethernet /     qca-wifi driver + firmware (wifi_3_0, qca_ol, umac)
    bridge
```

The control plane's own frames never touch the Wi-Fi driver directly: they
are ordinary Ethernet frames that the bridge forwards over the backhaul like
any other traffic. Radio knowledge and radio actions go through cfg80211 and
the daemons that own beacon and association state.

### Timing budget

The transport is not the critical path. The daemon's cadences are:

| Activity | Interval |
|---|---|
| Controller scheduling tick | 500 ms |
| Agent tick, Announce, backhaul reconcile | 2 s |
| Radio re-probe | 30 s |
| Airtime planner | 2 s |

Against these intervals the difference between an AF_PACKET receive
(tens of microseconds) and a kernel-module delivery (single microseconds) is
below 0.001% of the fastest tick. The fast paths exist for workloads that need
them, such as a time-synchronised slot protocol, and are selected
independently of the standard path.

---

## 3. Subsystems

### 3.1 AF_PACKET transport

`internal/transport` opens a non-blocking `AF_PACKET` `SOCK_DGRAM` socket
bound to EtherType `0x88B5`. With `SOCK_DGRAM` the kernel builds the Ethernet
header on send and strips it on receive, so the daemon handles payload and a
link-layer address (`Addr{Ifindex, MAC}`). Discovery uses the locally
administered multicast address `03:57:4d:53:48:01` (`03` = multicast +
locally administered; `57 4d 53 48` = "WMSH"), which needs no OUI
registration. Receive timestamps and `ethtool` coalescing parameters are read
through the same socket for the status JSON.

### 3.2 TPACKET_V3 mmap ring

`transport.OpenRing` creates an `AF_PACKET` `SOCK_RAW` socket, sets
`PACKET_VERSION = TPACKET_V3`, configures `PACKET_RX_RING` with
`struct tpacket_req3`, maps the ring and binds it to one interface. The kernel
writes frames into shared memory blocks; `Ring.Recv` walks the frames of each
block using atomic status checks and returns blocks to the kernel when
consumed. Incomplete blocks retire after 10 ms so latency stays bounded under
light load. The ring delivers frames without a copy per packet and without
kernel code; `TPACKET_V3` is available on every kernel since 3.2.

```
                 Go userspace
                      │
                 mmap'd ring
                 ┌──────────┐
                 │ block 0  │ ◄── kernel writes frames (softirq)
                 │ block 1  │     userspace polls Fd(), reads, releases
                 │ block …  │
                 └──────────┘
                      │
              AF_PACKET SOCK_RAW
                (TPACKET_V3)
```

### 3.3 nl80211 client

`internal/nl80211` is a dependency-free generic-netlink client. It resolves
the `nl80211` family and its multicast groups with `CTRL_CMD_GETFAMILY`,
builds requests with `genlmsg` framing, and parses replies with bounded
attribute walkers. The command and attribute numbers are taken from
`include/uapi/linux/nl80211.h`:

| Command | Number | Use |
|---|---|---|
| `GET_WIPHY` | 1 | Radio capabilities, bands, channels (`internal/radio`) |
| `SET_WIPHY` | 2 | Transmit power (`internal/radio`, guarded) |
| `GET_INTERFACE` | 5 | Operating channel, MLD state (`internal/radio`) |
| `NEW_INTERFACE` | 7 | Station and mesh-point vdev creation |
| `DEL_INTERFACE` | 8 | Vdev teardown |
| `GET_STATION` | 17 | Per-peer RSSI, bitrates, counters (by MAC) |
| `SET_STATION` | 18 | Airtime weight (`NL80211_ATTR_AIRTIME_WEIGHT` = 274) |
| `NEW_STATION` / `DEL_STATION` | 19 / 20 | Multicast: station associated / left |
| `DISCONNECT` | 48 | Multicast: station-side disconnect |
| `GET_SURVEY` | 50 | Channel noise, busy and active time |
| `REGISTER_FRAME` | 58 | Subscribe to a management-frame subtype (`NL80211_ATTR_FRAME_MATCH` = 91) |
| `FRAME` | 59 | Transmit a management frame |
| `FRAME_TX_STATUS` | 60 | Multicast: transmit completion, correlated by cookie |
| `SET_POWER_SAVE` | 61 | Disable power save on the backhaul station |
| `CH_SWITCH_NOTIFY` | 88 | Multicast: channel switch completed |
| `RADAR_DETECT` | 94 | Multicast: DFS radar |
| `VENDOR` | 103 | QCA vendor commands (`ATTR_VENDOR_ID` 195, `ATTR_VENDOR_SUBCMD` 196, `ATTR_VENDOR_DATA` 197) |

The QCA driver returns an empty station *dump* for AP and station vaps, so
station metrics are always fetched with a `GET_STATION` doit by MAC. The
`internal/radio` guard layer wraps every radio action in a capability check,
validation, persisted rollback state and a watchdog.

### 3.4 nl80211 event listener

`nl80211.OpenEventListener("mlme", "scan", "regulatory")` opens a dedicated
netlink socket, resolves the group IDs from `CTRL_ATTR_MCAST_GROUPS` and
joins them with `setsockopt(SOL_NETLINK, NETLINK_ADD_MEMBERSHIP)`. Unsolicited
messages arrive on the socket's file descriptor, which the daemon's `ppoll`
loop watches alongside its other descriptors. `Recv` parses each message into
an `Event{Cmd, Ifindex, MAC, FreqMHz, Attrs}`; `Attrs` aliases the receive
buffer so a `NEW_STATION` event can be fed to the station parser without a
copy. `EAGAIN` and `ENOBUFS` are reported and recoverable.

### 3.5 Management frames and client steering

`internal/steering` implements 802.11v BSS Transition Management on two paths.

**hostapd path.** `Request.Command()` renders a `BSS_TM_REQ` command
(`neighbor=<bssid>,<bssid-info>,<oper-class>,<channel>,<phy-type>`, with
`disassoc_timer`, `pref`, `abridged` and `valid_int` as configured) and
`Steer` sends it through the hostapd control socket. hostapd manages dialog
tokens and retries. `OperatingClass` and `PhyType` derive the neighbor-report
fields from band and width.

**Raw path.** `BTMFrame` builds the BTM Request action body (category 10,
action 7) with its request-mode bits, timers and neighbor-report
subelements; `BTMActionFrame` prepends the 802.11 MAC header with SA and
BSSID set to the transmitting interface's address, which cfg80211 requires.
`nl80211.SendFrame` transmits it with `NL80211_CMD_FRAME`, on the current
channel when `freqMHz` is 0, and returns the cookie for `FRAME_TX_STATUS`
correlation. `SteerRaw` combines the two for interfaces hostapd does not
manage, such as runtime 802.11s mesh vdevs. `Client.RegisterFrame`
subscribes a long-lived client socket to a frame subtype; the registration
lasts as long as the socket.

### 3.6 Vendor information element

`internal/vendorie` identifies WantasticMesh access points to each other and
to any client that inspects beacons. `Build` produces a 19-byte element:

```
Tag 0xDD · Length 17 · OUI 03:57:4D · Type 0x01
  version (1) · role (1: controller, 2: agent) · network ID (8)
  protocol version (2, LE) · capabilities (1)
    bit 0 backhaul available · bit 1 MLO capable · bit 2 6 GHz capable
```

`Parse` is the inverse; `Hex` renders the element for hostapd's
`vendor_elements` format; `Inject` and `Clear` apply it to a running BSS with
`SET vendor_elements` followed by `UPDATE_BEACON`. No kernel code is involved
and no OUI registration is needed: the OUI's first byte carries the
locally-administered bit.

### 3.7 QCA vendor commands

`nl80211.VendorCmd(ifindex, vendorID, subcmd, data)` wraps
`NL80211_CMD_VENDOR`. `QCAVendorID` is `0x001374`; the exported subcommand
IDs are `QCASubcmdGeneric` (`0x4a`: station info, channel info, statistics),
`QCASubcmdGetSetParam` (`0xc8`: frequency, channel width, ACS state) and
`QCASubcmdSpecial` (`0xce`). The wrapper carries an opaque `VENDOR_DATA`
payload and returns the reply payload; callers encode the driver-specific
attribute tree.

### 3.8 hostapd control and events

`hostapd.Conn` is a `unixgram` client for a hostapd control socket with
request/reply (`Request`, `RequestOK`), `ChanSwitch` with settle time, and
station enumeration. `hostapd.Listener` wraps a connection with a persistent
`ATTACH`, exposes its file descriptor for the `ppoll` loop, and dispatches
parsed events to an `EventHandler`:

| Event line | Handler | Payload |
|---|---|---|
| `AP-STA-CONNECTED` / `AP-STA-DISCONNECTED` | `OnStaConnect` / `OnStaDisconnect` | `StaEvent{MAC, Iface}` |
| `AP-CSA-FINISHED` | `OnCSAFinished` | `CSAEvent{Freq, Channel, Iface}` |
| `DFS-RADAR-DETECTED`, `DFS-CAC-COMPLETED`, `DFS-NOP-FINISHED` | `OnDFS` | `DFSEvent{Freq, Iface}` |

hostapd always knows its associated clients, so its event stream is the
authoritative source for station arrivals and departures on this driver.

### 3.9 Kernel modules

Two optional modules under `kernel/` give the control plane a kernel-side
presence. Both are GPL-2.0, build on Linux 5.4, 5.15 and 6.1 through
`LINUX_VERSION_CODE` guards, and ship with OpenWrt package definitions and
init scripts. They are built inside the target's kernel tree so that the
module `vermagic` matches the running kernel.

**`wmesh_ethertype.ko`** registers a `packet_type` handler for EtherType
`0x88B5` with `dev_add_pack` and exposes `/dev/wmesh` as a misc character
device. Received frames are queued in a ring (`ring_size` module parameter,
default 256 slots of `max_frame` bytes, default 1500) and read one per
`read()` call; `write()` injects a frame through `dev_queue_xmit` with
`LL_RESERVED_SPACE` headroom and `net_xmit_errno` error mapping. Each open
file has its own bounce buffer so user copies never run under the ring
spinlock; `poll()` reports readability. Every frame crosses the device with a
12-byte header:

```
bytes 0–3   ifindex        (uint32, little-endian)
bytes 4–9   MAC            (source on read, destination on write)
bytes 10–11 payload length (uint16, little-endian)
bytes 12+   payload
```

**`wmesh_genl.ko`** registers the generic-netlink family `WMESH` (version 1)
with one multicast group, `events`:

| Command | ID | Direction | Attributes |
|---|---|---|---|
| `GET_TOPO` | 1 | doit | reserved |
| `FRAME_RX` | 2 | multicast | `IFINDEX`, `MAC` (source), `FRAME`, `FRAME_LEN` |
| `FRAME_TX` | 3 | doit, `GENL_ADMIN_PERM` | `IFINDEX`, `MAC` (destination), `FRAME`, `FRAME_LEN` |
| `IFACE_EVENT` | 4 | multicast | `IFINDEX`, `EVENT_TYPE` (1 up, 2 down, 3 register, 4 unregister) |

Attributes: `IFINDEX` (1, u32), `MAC` (2, 6 bytes), `FRAME` (3, binary up to
1500 bytes), `FRAME_LEN` (4, u16), `EVENT_TYPE` (5, u8). The module's own
`0x88B5` handler multicasts received frames to subscribers, a netdevice
notifier multicasts interface state changes, and `genl_has_listeners`
short-circuits both when nobody is subscribed so an idle module allocates
nothing. `FRAME_TX` builds the Ethernet header with `dev_hard_header` and
transmits with `dev_queue_xmit`.

Packaging: `kernel/*/openwrt/Makefile` (`kmod-wmesh-ethertype`,
`kmod-wmesh-genl`, autoload at 89 and 91) and `kernel/*/openwrt/init.d/`
for installations outside opkg.

```sh
# Inside a QSDK/OpenWrt build tree
make package/wmesh-ethertype/compile V=s
make package/wmesh-genl/compile V=s
opkg install kmod-wmesh-ethertype_*.ipk kmod-wmesh-genl_*.ipk
```

The hosted installer loads prebuilt modules for the running kernel when the
release channel provides them and otherwise leaves the daemon on the standard
AF_PACKET path.

---

## 4. API reference

All functions return `ErrUnsupported` on non-Linux builds. None allocate on
the hot path beyond what is noted.

### `internal/transport`

```go
const EtherType = 0x88B5
type Addr struct { Ifindex int32; MAC [6]byte }

// TPACKET_V3 ring
func OpenRing(ifname string, ethertype uint16, blockSize, blockCount int) (*Ring, error)
func (r *Ring) Recv(buf []byte) (int, Addr, error)   // next frame from the mapped ring
func (r *Ring) Fd() int                              // for ppoll
func (r *Ring) Close() error

// /dev/wmesh client (wmesh_ethertype.ko)
func OpenCharDev() (*CharDev, error)
func (c *CharDev) Recv(buf []byte) (int, Addr, error) // strips the 12-byte header
func (c *CharDev) Send(buf []byte, to Addr) error      // prepends the 12-byte header
func (c *CharDev) Fd() int
func (c *CharDev) Close() error
```

### `internal/nl80211`

```go
func Open() (*Client, error)
func (c *Client) GetStation(ifindex int, mac [6]byte) (Station, bool, error)
func (c *Client) Stations(ifindex int) ([]Station, error)
func (c *Client) SurveyInUse(ifindex int) (Survey, bool, error)
func (c *Client) VendorCmd(ifindex int, vendorID, subcmd uint32, data []byte) ([]byte, error)
func (c *Client) SendFrame(ifindex int, freqMHz uint32, frame []byte) (cookie uint64, err error)
func (c *Client) RegisterFrame(ifindex int, frameType uint16, match []byte) error

// one-shot helpers over a temporary client
func GetStation(ifindex int, mac [6]byte) (Station, bool, error)
func SurveyInUse(ifindex int) (Survey, bool, error)
func SetStationAirtimeWeight(ifindex int, mac [6]byte, weight uint16) error
func SetPowerSave(ifindex int, on bool) error
func NewStationInterface(phy int, ifname string, fourAddr bool) error
func NewMeshInterface(phy int, ifname string) error
func DeleteInterface(ifindex int) error
func VendorCmd(ifindex int, vendorID, subcmd uint32, data []byte) ([]byte, error)
func SendFrame(ifindex int, freqMHz uint32, frame []byte) (uint64, error)

// multicast events
func OpenEventListener(groups ...string) (*EventListener, error)
func (l *EventListener) Recv(buf []byte) (Event, error)
type Event struct { Cmd uint8; Ifindex int; MAC [6]byte; FreqMHz uint32; Attrs []byte }
const CmdNewStation = 19; CmdDelStation = 20; CmdDisconnect = 48
const CmdChSwitchNotify = 88; CmdRadarDetect = 94; CmdVendor = 103
const QCAVendorID = 0x001374
const QCASubcmdGeneric = 0x4a; QCASubcmdGetSetParam = 0xc8; QCASubcmdSpecial = 0xce
```

`Station` carries MAC, signal, inactivity, RX/TX bitrate (100 kbit/s units),
packets, retries, failures, bytes, RX/TX duration and airtime weight, with a
`Have` bitmask naming the fields the driver supplied. `Survey` carries
frequency, noise, active and busy time.

### `internal/steering`

```go
type Target struct { BSSID [6]byte; OperClass, Channel, PhyType uint8 }
type Request struct {
    StaMAC        [6]byte
    Targets       []Target
    DisassocTimer int   // 0 omits
    Preferred     bool  // pref=1
    Abridged      bool  // abridged=1
    ValidInterval int   // 0 omits
}
func (r Request) Command() string                      // hostapd BSS_TM_REQ line
func Steer(conn Commander, req Request) error          // via hostapd
func SteerRaw(ifindex int, freqMHz uint32, ownMAC [6]byte, dialogToken byte, req Request) error
func BTMFrame(dialogToken, reqMode byte, disassocTimer uint16, validityInterval byte, neighbors []Neighbor) []byte
func BTMActionFrame(ownMAC, staMAC [6]byte, dialogToken byte, req Request) []byte
func OperatingClass(band uint8, widthMHz uint16) uint8
func PhyType(band uint8, widthMHz uint16) uint8
```

### `internal/vendorie`

```go
const Size = 19
type Capabilities struct { Backhaul, MLO, SixGHz bool }
func Build(role byte, networkID [8]byte, caps Capabilities) []byte
func Parse(ie []byte) (role byte, networkID [8]byte, caps Capabilities, ok bool)
func Hex(ie []byte) string
func Inject(conn Commander, role byte, networkID [8]byte, caps Capabilities) error
func Clear(conn Commander) error
```

### `internal/hostapd`

```go
func Open(path string) (*Conn, error)
func (c *Conn) Request(cmd string, timeout time.Duration) (string, error)
func (c *Conn) RequestOK(cmd string, timeout time.Duration) error
func (c *Conn) ChanSwitch(tail []string, settle time.Duration) error
func (c *Conn) Stations(timeout time.Duration) ([]string, error)
func (c *Conn) Attach(timeout time.Duration) error
func (c *Conn) WaitEvent(substr string, deadline time.Duration) (string, error)

func NewListener(socketPath, iface string, handler EventHandler) (*Listener, error)
func (l *Listener) Fd() int
func (l *Listener) Dispatch() error
func (l *Listener) Close() error
type EventHandler interface {
    OnStaConnect(StaEvent); OnStaDisconnect(StaEvent)
    OnCSAFinished(CSAEvent); OnDFS(DFSEvent)
}
func ParseStaEvent(line string) (StaEvent, bool)
func ParseCSAEvent(line string) (CSAEvent, bool)
func ParseDFSEvent(line string) (DFSEvent, bool)
```

### `internal/wmeshgenl`

```go
func Open() (*Client, error)                               // resolves family "WMESH"
func (c *Client) SendFrame(ifindex int, dstMAC [6]byte, payload []byte) error // FRAME_TX
func (c *Client) SubscribeEvents() error                   // joins group "events"
func (c *Client) RecvEvent(buf []byte) (Event, error)
func (c *Client) Fd() int
func (c *Client) Close() error
type Event struct { Cmd uint8; Ifindex int; MAC [6]byte; Frame []byte; EvType uint8 }
const CmdGetTopo = 1; CmdFrameRX = 2; CmdFrameTX = 3; CmdIfaceEvent = 4
const AttrIfindex = 1; AttrMAC = 2; AttrFrame = 3; AttrFrameLen = 4; AttrEventType = 5
const EvIfUp = 1; EvIfDown = 2; EvIfRegister = 3; EvIfUnregister = 4
```

A client that has subscribed to events is used only for receiving; requests go
through a separate client, because a reply read on a subscribed socket would
discard any multicast event queued ahead of it.

### Netlink constants

| Constant | Value |
|---|---|
| `SOL_NETLINK` | 270 |
| `NETLINK_ADD_MEMBERSHIP` | 1 |
| `NETLINK_DROP_MEMBERSHIP` | 2 |
| `TPACKET_V3` | 2 |
| `PACKET_RX_RING` | 5 |
| `PACKET_VERSION` | 10 |

---

## 5. Performance

### Parser and builder cost

Measured with `go test -bench` on the build host (amd64, Go 1.24). Every
operation on the receive path is allocation-free.

| Operation | Time | Allocations |
|---|---|---|
| TPACKET_V3 block descriptor parse | 0.7 ns | 0 |
| TPACKET_V3 frame header parse | 0.7 ns | 0 |
| `/dev/wmesh` header encode / decode | 5.5 / 5.8 ns | 0 |
| nl80211 event parse | 14 ns | 0 |
| nl80211 multicast-group parse (family resolution, once) | 170 ns | 6 |
| WMESH event parse | 77 ns | 1 |
| WMESH request build | 65 ns | 0 |
| Vendor IE build / parse | 32 / 9 ns | 1 / 0 |
| BTM action-frame body build | 33 ns | 1 |
| `BSS_TM_REQ` command render | 126 ns | 2 |
| hostapd station event parse | 50 ns | 0 |
| hostapd DFS event parse | 155 ns | 1 |

### Transport paths

| Path | Kernel code | Delivery | Copies |
|---|---|---|---|
| `AF_PACKET` `SOCK_DGRAM` (default) | none | socket receive, tens of µs | one per frame |
| `TPACKET_V3` ring | none | shared-memory blocks, 10 ms retire bound | none per frame |
| `/dev/wmesh` (`wmesh_ethertype.ko`) | module | character device, single µs | one per frame via bounce buffer |
| `WMESH` genetlink (`wmesh_genl.ko`) | module | netlink multicast | one per frame into the netlink message |

The default path serves the daemon's 500 ms and 2 s cadences with margin of
four orders of magnitude; the faster paths are selected per deployment.

### Test coverage

`go test ./...` runs 360 tests and 22 benchmarks across 22 packages. The
packages in this reference contribute parser round-trips, malformed-input
rejection, overflow guards, header padding, event parsing for every command,
`BSS_TM_REQ` rendering, BTM frame layout against the IEEE 802.11-2016 field
definitions, vendor IE vectors, and `/dev/wmesh` framing over pipes. All
packages cross-compile for `linux/arm64` with `CGO_ENABLED=0`.

# EasyMesh removal and WantasticMesh replacement plan

Research snapshot: 2026-11-17. Evidence-based plan to remove the proprietary
QCA EasyMesh stack from QSDK 12+ routers (IPQ5332/IPQ9574) and replace it with
WantasticMesh's own open implementation. This is a research document, not an
execution log.

---

## 1. EasyMesh stack inventory (confirmed on T2 devices)

### 1.1 Userspace daemons and libraries

The following packages were confirmed installed on both T2 units (IPQ9574,
OpenWrt 19.07-SNAPSHOT, kernel 5.4.213, QCA proprietary unified Wi-Fi driver).

| Package | Version | Role |
|---|---|---|
| `qca-ezmesh` | gdc773b1 | Main EasyMesh daemon — combined controller/agent. Runs as `/usr/sbin/ezmesh -d -C <conf> -P 7777 -cfg80211`. Links `libwifisoncfg.so`, `libhyfi-bridge.so`, `libwpa2.so`, QCA netlink wrappers and libnl. |
| `qca-ezmesh-cmn` | gdc773b1 | Common libraries: `libezmeshcore.so` (HyFi radio/MLD enumeration, 1905 media-type mapping), `libieee1905layer.so` (1905 TLV fragmentation, service layer, event dispatch). |
| `qca-ezmesh-alg` | gdc773b1 | Steering/policy library: `libezmeshalg.so` (AP steering decisions, serving-capacity metrics, backhaul measurement, 6 GHz preference, periodic 1905 link-metric query). |
| `qca-wsplcd-map` | g9cb0f01 | Wi-Fi Simple Configuration Push Daemon with Multi-AP extensions. Synchronises credentials between APs via IEEE 1905 and WPS. With `MapEnable=0` its `-M` policy is inactive but the daemon still runs. Depends on `libieee1905`, `libwifisoncfg`, `libwpa2`. |
| `qca-whc-repacd-map` | g9cb0f01 | Rapid Extender Auto-Configuration Daemon (MAP variant). Shell scripts that drive backhaul selection, Wi-Fi restart, and SON service lifecycle. Depends on `qca-wsplcd-map`, `qca-ieee1905-init`, `libwifisoncfg`. |
| `qca-whc-init` | 1 | WHC (Wi-Fi Home Coverage) init glue — UCI defaults and service integration for the WHC stack. |
| `qca-ieee1905-init` | 1 | Init script and UCI config for the IEEE 1905 stack. |
| `libieee1905` | g9cb0f01 | QCA's IEEE 1905.1 library. Exports `ieee1905Init`, `ieee1905MessageSetup`, `ieee1905MessageSend`, `ieee1905DispatchMessage`, `ieee1905TLVTypeFind`, `ieee1905FragmentedMessageCheck`, `ieee1905SecurityCheck`. Distinct from the iopsys open-source project of the same name. |
| `libwifisoncfg` | g9cb0f01-dirty | QCA Wi-Fi SON configuration API — thin cfg80211 wrappers (`getStationInfo_cfg80211`, `getChannelInfo_cfg80211`, `setFreq_cfg80211`, `setParam_cfg80211`, etc.) that delegate to external `wifi_cfg80211_send_*` helpers. Uses QCA vendor nl80211 (OUI 0x001374). |
| `libhyficommon` | g9cb0f01-dirty | Common utilities shared across all HyFi/SON/EasyMesh packages. |
| `qca-libhyfi-bridge` | g9cb0f01 | Userspace half of the HyFi bridge. Depends on `kmod-qca-hyfi-bridge`. |
| `qca-hyctl` | g9cb0f01 | HyFi bridge control utility. |
| `qca-son-mem-debug` | g9cb0f01 | SON memory debugger — depended on by most EasyMesh packages. |
| `qca-wifison-ext-lib` | g9cb0f01 | SON extension library. |
| `qti-autorole` | g9cb0f01 | Automatic role selection (controller vs. agent). |
| `libwpa2` | (linked) | WPA/WPS credential helpers used by ezmesh and wsplcd. |
| `hyfi-ui` / `luci-hyfi*` / `luci-whc*` | 1 | LuCI web UI tabs for HyFi/WHC/SON monitoring/configuration. |

### 1.2 Kernel modules

| Module | Package | Loaded | Role |
|---|---|---|---|
| `hyfi_bridging` | `kmod-qca-hyfi-bridge` | Yes (135168 bytes, 1 user) | HyFi hybrid bridge/forwarding: hardware address tables, multicast stats, path aggregation, vendor-specific L2 path selection. Registers a generic-netlink family. |
| `emesh_sp` | `kmod-emesh-sp` | Yes (73728 bytes, 1 user: `hyfi_bridging`) | Service-priority/QoS: `sp_mapdb_*` SAWF/SCS/MSCS rule tables. Registers a generic-netlink family (`SP_GNL_ATTR_*`). |

### 1.3 Init scripts and supervisors

| Script | Purpose |
|---|---|
| `/etc/init.d/ezmesh` | Starts/stops the `ezmesh` daemon under procd. |
| `/etc/init.d/install_ezmesh` (`S99install_ezmesh`) | Boot-time package installer — if `/usr/sbin/ezmesh` is missing, it re-installs from an on-flash package cache. Package deletion alone is NOT a safe disable: this script can undo it. |
| `/etc/init.d/wsplcd` | Supervises `wsplcd`. |
| `/etc/init.d/repacd` (via `qca-whc-repacd-init`) | Drives Wi-Fi restart, backhaul selection, SON lifecycle. |

### 1.4 Control FIFOs (ezmesh IPC)

Confirmed from `inventory/artifacts/t2-b/ezmesh-cmd` (a shell script):

- `/var/run/ezmesh-ctrl-cmd.fifo` — controller: `chanprefquery`, `topopt`, `peer_bss_info <args>`
- `/var/run/ezmesh-agent-cmd.fifo` — agent: `bkscan`

These are thin one-way triggers. With ezmesh stopped, the FIFOs have no reader.

### 1.5 Names from the brief NOT found on this platform

The following names were given in the task brief but do NOT appear in the T2
device inventory, the QSDK package lists, or any research source for this
firmware:

| Name | Status |
|---|---|
| `qca-ezmesh-ctrl` / `qca-ezmesh-agent` (separate controller/agent packages) | Not found. This firmware uses a single `qca-ezmesh` package. QSDK 12+ appears to have a combined daemon; older SPF releases or other build configs may split them. |
| `qca-mesh-ctrl` | Not found on T2 or in any QSDK 12 source. May be a different platform. |
| `qca-son-daemon` | Not found. The SON components here are `qca-ezmesh`, `qca-whc-repacd-map`, and `qca-wsplcd-map`, not a standalone SON daemon. |
| `son-mem-debug` | Present as `qca-son-mem-debug` (note the `qca-` prefix). |
| `hyfi-multiap` | Not found. HyFi on this platform is `kmod-qca-hyfi-bridge` + `qca-libhyfi-bridge`. |
| `ath11k_mesh` / `ath11k` / `ath12k` | **Not present.** The T2 driver stack is the QCA proprietary unified driver: `wifi_3_0.ko` / `qca_ol.ko` / `umac.ko` / `cfg80211.ko` (QCA-patched). NOT mainline ath11k/ath12k. See section 4. |

---

## 2. Driver and firmware stack (critical boundary)

### 2.1 The T2 Wi-Fi driver is NOT ath11k/ath12k

The loaded kernel module chain is:

```
wifi_3_0 → qca_ol → umac → qdf → cfg80211 (QCA-patched)
                 → mem_manager
                 → qca_spectral
                 → ipq_cnss2 (platform/firmware loader)
```

This is the proprietary Qualcomm unified driver (`qca-wifi-unified-profile`,
`kmod-qca-wifi`). It is NOT the upstream Linux `ath11k` or `ath12k` driver.
Key differences:

- **cfg80211 is QCA-patched** (supports vendor subcmds, `cfg80211tool`,
  `wlanconfig`, `exttool`).
- **hostapd/wpa_supplicant are QCA-forked** (carry `multi_ap`, MLO, EasyMesh
  extensions, `ADD bss_config`, vendor WPS).
- **Station dump is empty on AP/STA vaps** — a QCA firmware behaviour. Must use
  doit GET_STATION by MAC.
- **RSSI is positive** (magnitude) on some builds — requires `WMESH_QCA_RSSI_MAGNITUDE`.

### 2.2 Achievable independence boundary

**What we CAN remove:** the EasyMesh userspace overlay (daemons, libraries,
init scripts, LuCI modules) and the mesh-specific kernel modules
(`hyfi_bridging`, `emesh_sp`) subject to the NSS-ECM constraint in section 5.

**What we MUST keep:** the QCA driver (`wifi_3_0`/`qca_ol`/`umac`), firmware,
QCA-patched cfg80211, and QCA-forked hostapd/wpa_supplicant. These are
essential for radio operation on these SoCs. There is no mainline ath12k
support with matching firmware for QSDK images on IPQ9574 at this time.

**Our own signature means:** an MIT-licensed Go daemon that owns mesh topology,
backhaul formation, channel coordination, self-healing, client steering, and
status reporting — using only standard nl80211 and hostapd/wpa_supplicant
control-socket interfaces. No proprietary `.so` linkage, no vendor IPC after
ezmesh removal.

### 2.3 QCA vendor nl80211 interface

Recovered from `libwifisoncfg.so` (see `research/NL80211-VENDOR-MAP.md`):

- **OUI:** `0x001374` (Qualcomm Atheros vendor ID)
- **Vendor subcmds:** `0xc8` (200) for get/set param, `0x4a` (74) for generic commands, `0xce` (206) for a special-case path (confidence: medium)
- **Generic command IDs:** getStationInfo=0xd6, getChannelInfo=0xd8, getPhyStats=0xdb, getStaStats=0xe0, getNoiseFloor=0x14c, etc. (confidence: high on values, medium on semantic mapping)
- **Getparam IDs:** getChannelWidth=0x7a, getAcsState=0x135, getCacState=0x136, getFreq=0x264, etc.

**wmeshd does NOT use any QCA vendor nl80211 commands.** All telemetry and
control is through standard nl80211 and hostapd/wpa_supplicant control sockets.
The vendor commands are listed here for completeness — they are what ezmesh
uses internally.

Standard nl80211 provides: MLD address (`NL80211_ATTR_MLD_MAC`), interface
info, station metrics (by-MAC doit), survey data, power save control, interface
creation/deletion, wiphy info. These are sufficient for wmeshd's needs.

---

## 3. What EasyMesh provides vs. what wmeshd replaces

### 3.1 Capability comparison

| EasyMesh function | How QCA implements it | wmeshd status | Gap |
|---|---|---|---|
| **Topology discovery** (1905.1 CMDU 0x0000, multicast 01:80:c2:00:00:13) | `libieee1905` + `ezmesh` | **DONE** — own protocol: Announce/Query on EtherType 0x88B5, multicast 03:57:4d:53:48:01, authenticated X25519+HMAC exchange | None. wmeshd topology is richer (measured RSSI, per-link confidence, MLO metadata, GPS). |
| **AP autoconfiguration** (1905.1 search/response, Multi-AP profile) | `ezmesh` controller pushes config via 1905 | **Partial** — channel/power coordination is DONE (`internal/coord`); per-BSS config push is not implemented | Need: credential distribution for new APs (fronthaul SSIDs). Backhaul credentials are already self-derived. |
| **Client steering** (802.11v BTM, 802.11k RRM beacon reports) | `libezmeshalg.so` steering decisions, executed via hostapd | **Not started** | Need: send `BSS_TM_REQ` via hostapd ctrl socket, collect beacon reports via `REQ_BEACON`, build a steering decision engine. Standard hostapd commands exist for both. |
| **Backhaul formation** (WPS M8 credential push via wsplcd, 4addr STA) | `qca-wsplcd-map` + `ezmesh` + hostapd Multi-AP extensions | **DONE** — `internal/backhaul` forms WPA3-SAE STA at runtime (NL80211_CMD_NEW_INTERFACE + wpa_supplicant global ctrl). Self-healing: reconcile loop re-forms on drop. | None. Proven on 6 GHz, 160 MHz, EHT. |
| **MLO backhaul** (802.11be multi-link association) | Vendor hostapd MLO, vendor config | **DONE** — `internal/backhaul/mlo.go` forms MLD AP + station at runtime. 2.7-2.9 Gbit/s measured. | None. AP side still manual; needs wmeshd AP-side MLO automation. |
| **Backhaul optimization** (channel/power selection, ACS, DFS) | `ezmesh` + `libezmeshalg.so` channel-preference, ACS delegation | **DONE** — `internal/coord` plans channels, hostapd `CHAN_SWITCH` with `AP-CSA-FINISHED` event confirmation. Backhaul radios are respected (never retuned). | None for channel planning. ACS delegation (initial boot channel selection) is not yet integrated. |
| **DFS coordination** (radar detection, CAC, channel avoidance) | Driver firmware + hostapd + ezmesh coordination | **Partial** — hostapd manages DFS/CAC per radio; wmeshd reads CAC state via nl80211. Cross-node DFS coordination (channel avoidance lists) is not yet propagated. | Need: propagate DFS avoidance lists across the mesh via the control protocol. |
| **Security credential distribution** (WPS/DPP to new enrollees) | `wsplcd` pushes credentials via 1905 M8 | **Not started** for fronthaul. Backhaul uses HMAC-derived SAE password (no DPP/WPS needed). | Need: DPP or a push mechanism for fronthaul SSID/PSK to new APs. Per-node identity is a separate security gate (see SECURITY.md). |
| **Traffic separation** (fronthaul/backhaul VLANs, 4addr WDS) | HyFi bridge (`hyfi_bridging.ko`), Multi-AP VLAN tagging | **Partial** — wmeshd creates 4addr STA and bridges to br-lan. Full VLAN-based separation (tagged fronthaul/backhaul) is bridge config scripts, not daemon logic. | Need: VLAN config templates for multi-SSID separation. |
| **L2 path selection** (HyFi hybrid forwarding) | `hyfi_bridging.ko` hardware address tables, path aggregation | **Not needed** — wmeshd uses standard Linux bridge + 4addr WDS. No proprietary L2 path selection. | Risk: removing hyfi_bridging may expose L2 loops in multi-uplink topologies. See section 5. |
| **QoS / service priority** (SAWF/SCS/MSCS) | `emesh_sp.ko` + `libezmeshalg.so` DSCP/SAWF generic-netlink | **Not started** | Low priority. Standard Linux tc/iptables can provide basic QoS. SAWF is a vendor extension. |
| **Status reporting** | `ezmesh` UCI + 1905 topology response | **DONE** — `cmd/wmeshd/status_json.go` writes machine-readable JSON: radios, links, surveys, telemetry, GPS, coordination plan. | None. |

### 3.2 Summary of gaps requiring new code

1. **Client steering engine** — 802.11v BTM + 802.11k beacon reports via hostapd
2. **DFS avoidance propagation** — share channel avoidance lists across nodes
3. **Fronthaul credential distribution** — DPP or a secure config-push protocol
4. **AP-side MLO automation** — script MLO AP BSS creation (station side is done)
5. **VLAN traffic-separation templates** — bridge/VLAN config for multi-SSID

---

## 4. Dependency graph — what breaks when each component is removed

### 4.1 Package dependency chain

```
kmod-qca-nss-ecm-premium
  └── kmod-emesh-sp  ←── CANNOT REMOVE without breaking NSS offload
        └── kmod-qca-hyfi-bridge
              └── qca-libhyfi-bridge
              └── qca-hyctl
              └── qca-ezmesh (+ -cmn, -alg)
              └── qca-son-mem-debug

kmod-qca-hyfi-bridge
  └── kmod-qca-ssdk-nohnat
  └── kmod-emesh-sp

qca-ezmesh → {kmod-qca-hyfi-bridge, qca-libhyfi-bridge, qca-hyctl,
               libhyficommon, libwifisoncfg, libwpa2, qca-son-mem-debug,
               qti-autorole, qca-cfg80211, qca-ezmesh-cmn}

qca-wsplcd-map → {qca-ieee1905-init, libhyficommon, libwpa2, libieee1905,
                   libwifisoncfg, qca-son-mem-debug, qca-wsplcd-init}

qca-whc-repacd-map → {qca-whc-init, qca-ieee1905-init, qca-ssdk-shell,
                       libhyficommon, libwifisoncfg, qca-wsplcd-map, ethtool}
```

### 4.2 Critical constraint: emesh_sp and NSS ECM

**`kmod-qca-nss-ecm-premium` DEPENDS ON `kmod-emesh-sp`.**

The NSS ECM (Enhanced Connection Manager) is the hardware offload engine. It
accelerates IP forwarding, NAT, and connection tracking in the QCA NSS
co-processor. Removing `emesh_sp.ko` breaks the ECM dependency chain and
disables hardware offload, dropping WAN throughput from line rate to CPU-bound
software forwarding.

**Options:**
- **A. Keep emesh_sp loaded but unused.** The module has no active userspace
  consumer once ezmesh is stopped. `hyfi_bridging` is the only kernel user
  (1 reference count). If hyfi_bridging is unloaded, emesh_sp's refcount drops
  to zero but it stays loaded. NSS ECM continues to work. **This is the
  recommended path.**
- **B. Rebuild kmod-qca-nss-ecm without the emesh_sp dependency.** Requires
  QSDK kernel/module source and a custom build. Feasible if the QSDK build
  system is available, but risky (untested ABI change).
- **C. Remove emesh_sp and accept the offload loss.** Only for a test/lab
  environment.

### 4.3 hyfi_bridging removal

`hyfi_bridging.ko` can be unloaded if ezmesh is stopped first (it has 1 user:
none in the kernel chain, the "1" is likely from userspace `qca-libhyfi-bridge`
opening its netlink family).

**What breaks:** HyFi's vendor L2 path selection disappears. The standard Linux
bridge takes over all L2 forwarding. In a topology with multiple uplinks
(redundant backhaul links to different APs), the standard bridge may create L2
loops. STP must be enabled, or the topology must be tree-structured (single
uplink per leaf).

**What survives:** standard bridge forwarding, 4addr WDS, VLAN tagging, ARP/ND.

### 4.4 Removal safety tiers

| Tier | Action | Breaks | Reversible |
|---|---|---|---|
| **1 — Disable** | `uci set ezmesh.config.Enable=0; uci set wsplcd.config.MapEnable=0; uci commit; /etc/init.d/ezmesh stop; /etc/init.d/wsplcd restart` | EasyMesh mesh (topology/steering/credential sync). AP/client service continues. | Yes: restore UCI values + restart. Already done on both T2s. |
| **2 — Disable init** | `/etc/init.d/ezmesh disable; /etc/init.d/install_ezmesh disable` | Prevents boot-time re-enable and the auto-reinstaller. | Yes: re-enable. |
| **3 — Unload hyfi** | `rmmod hyfi_bridging` (after tier 1) | HyFi L2 path selection. Standard bridge takes over. | Yes: `insmod hyfi_bridging`. |
| **4 — Remove userspace** | `opkg remove qca-ezmesh qca-ezmesh-alg qca-ezmesh-cmn qca-whc-repacd-map qca-wsplcd-map qca-whc-repacd-init qca-wsplcd-init` (then LuCI: `hyfi-ui luci-hyfi* luci-whc*`) | All EasyMesh userspace. | Requires opkg reinstall from a package cache. |
| **5 — Remove shared libs** (after verifying no other consumer) | `opkg remove libieee1905 qca-ieee1905-init libwifisoncfg qca-libhyfi-bridge qca-hyctl qca-son-mem-debug qca-wifison-ext-lib qti-autorole libhyficommon` | Shared libraries. Only safe after confirming no other package uses them. | Requires opkg reinstall. |
| **6 — Unload kernel modules** | `rmmod hyfi_bridging; rmmod emesh_sp` (emesh_sp refcount must be 0) | HyFi bridge + QoS service priority. | `insmod` to restore. NSS ECM package still present but its dependency on emesh_sp means opkg may complain. |

**Do NOT remove `kmod-emesh-sp` or `kmod-qca-hyfi-bridge` packages** unless a
custom-built `kmod-qca-nss-ecm` without the dependency is available.

---

## 5. What wmeshd needs direct access to (driver/firmware interfaces)

### 5.1 Standard nl80211 (via `internal/nl80211`)

| Operation | nl80211 command | Used in wmeshd |
|---|---|---|
| Create STA vdev | `NL80211_CMD_NEW_INTERFACE` (iftype managed, opt. 4addr) | `internal/backhaul` — backhaul STA creation |
| Delete vdev | `NL80211_CMD_DEL_INTERFACE` | `internal/backhaul` — teardown |
| Station metrics (by MAC) | `NL80211_CMD_GET_STATION` (doit, not dump) | `internal/nlwifi` — backhaul + associated peer telemetry |
| Station dump | `NL80211_CMD_GET_STATION` (dump) | `internal/nlwifi` — works on generic nl80211; **empty on QCA AP vaps** (use doit by MAC instead) |
| Survey data | `NL80211_CMD_GET_SURVEY` | `internal/nlwifi` — channel noise/busy/active |
| Power save control | `NL80211_CMD_SET_POWER_SAVE` | `internal/backhaul` — disable PS on STA |
| Interface info | `NL80211_CMD_GET_INTERFACE` | `internal/radio` — MLD address, wiphy mapping |
| Wiphy info | `NL80211_CMD_GET_WIPHY` | `internal/radio` — band/channel/mode discovery |
| Set TX power | `NL80211_CMD_SET_WIPHY` | `internal/radio` — guarded power changes |
| Airtime weight | `NL80211_CMD_SET_STATION` | `internal/nlwifi` — per-station fairness |

### 5.2 hostapd control socket

| Command | Used for |
|---|---|
| `CHAN_SWITCH <count> <freq> ...` | Coordinated channel switch (CSA) |
| `AP-CSA-FINISHED` (event) | Confirm CSA completed before next change |
| `STA-FIRST` / `STA-NEXT <mac>` | Enumerate associated stations (topology) |
| `STATUS` | BSS state, channel, SSID |
| `ADD bss_config=<if>:<conf>` | Runtime BSS creation (AP-side backhaul/MLO) |
| `BSS_TM_REQ <mac> ...` | 802.11v client steering (future) |
| `REQ_BEACON <mac> ...` | 802.11k beacon report request (future) |

### 5.3 wpa_supplicant global control socket

| Command | Used for |
|---|---|
| `INTERFACE_ADD <if> <conf> ...` | Adopt STA vdev into running supplicant |
| `INTERFACE_REMOVE <if>` | Remove from supplicant on teardown |
| `ADD_NETWORK` / `SET_NETWORK` / `ENABLE_NETWORK` | Configure SAE association |
| `REMOVE_NETWORK all` | Teardown cleanup |
| `STATUS` | Association state check |
| `SCAN` / `SCAN_RESULTS` | Backhaul AP discovery |

### 5.4 Platform tools (vendor, non-essential)

| Tool | Used for | Survives ezmesh removal |
|---|---|---|
| `cfg80211tool <if> powersave 0` | QCA-specific power-save disable (belt-and-suspenders alongside nl80211 SET_POWER_SAVE) | Yes — this is a driver tool, not an ezmesh component |

---

## 6. What breaks in wmeshd when ezmesh is removed

### 6.1 ezmesh FIFO triggers become dead code

`internal/radio/vendoripc.go` writes to `/var/run/ezmesh-ctrl-cmd.fifo` and
`/var/run/ezmesh-agent-cmd.fifo`. With ezmesh stopped, the FIFOs have no
reader. The `VendorTrigger` already handles this gracefully
(`ErrVendorUnavailable` on O_WRONLY|O_NONBLOCK with no reader), so no crash
occurs — but the triggers (`ChanPrefQuery`, `BackhaulScan`,
`TopologyOptimize`) do nothing.

**Action:** gate vendor trigger calls on ezmesh presence, or remove them. The
coordination engine (`internal/coord`) already plans channels independently;
the FIFO path was an optional delegation to the vendor.

### 6.2 IEEE 1905 observer goes silent

The `observedNeighbors` path in `cmd/wmeshd/roles.go` listens for IEEE 1905
topology discovery frames (EtherType 0x893a, multicast 01:80:c2:00:00:13). With
ezmesh stopped, **no process emits 1905 frames**, so this observer sees nothing.

**Impact:** LOW. The 1905-observed links were always marked `approxConf = 32`
(low confidence). The measured nl80211 path (`measuredNeighbors`) provides
real RSSI at confidence 200 for every associated peer. The 1905 observer was a
fallback; measured links are the primary topology input.

**Action:** leave the observer in place (it costs nothing — idle AF_PACKET
socket), but do not rely on it for topology in an ezmesh-free deployment.

### 6.3 cfg80211tool call in backhaul

`backhaul.KeepAwake()` shells out to `cfg80211tool <if> powersave 0` as a
belt-and-suspenders path alongside the standard nl80211 `SET_POWER_SAVE`. This
tool is part of the QCA driver package (`qca-cfg80211`), NOT ezmesh, so it
survives removal. No change needed.

---

## 7. Steps to remove EasyMesh from a QSDK build

### 7.1 Runtime removal (on a live device, staged)

Execute in order. After each stage, verify: SSH accessible, AP interfaces
present, clients can associate, backhaul link (if wmeshd is running) stays up.

```sh
# Stage 1: Disable via UCI (already done on T2s)
uci set ezmesh.config.Enable=0
uci set wsplcd.config.MapEnable=0
uci commit ezmesh
uci commit wsplcd
/etc/init.d/ezmesh stop
/etc/init.d/wsplcd restart
# Verify: no ezmesh process, wsplcd running without -M flag

# Stage 2: Prevent boot-time re-enable
/etc/init.d/ezmesh disable
/etc/init.d/install_ezmesh disable
# Verify: ls -la /etc/rc.d/ — no S??ezmesh or S??install_ezmesh symlinks

# Stage 3: Optional — unload hyfi (test bridge behavior first)
rmmod hyfi_bridging    # only if no L2 loops expected
# Verify: bridge fdb, STP, client connectivity

# Stage 4: Remove userspace (after verifying wmeshd runs correctly)
opkg remove --force-removal-of-dependent-packages \
  qca-ezmesh qca-ezmesh-alg qca-ezmesh-cmn \
  qca-whc-repacd-map qca-whc-repacd-init \
  qca-wsplcd-map qca-wsplcd-init \
  hyfi-ui luci-hyfi luci-hyfi-advanced \
  luci-whc luci-whc-lbd luci-whc-lbd-advanced \
  luci-whc-lbd-diaglog luci-whc-repacd luci-whc-repacd-advanced

# Stage 5: Remove shared libs (ONLY after confirming no other consumer)
opkg remove libieee1905 qca-ieee1905-init qca-libhyfi-bridge \
  qca-hyctl qca-son-mem-debug qca-wifison-ext-lib qti-autorole

# DO NOT remove: kmod-emesh-sp, kmod-qca-hyfi-bridge (NSS ECM dependency)
# DO NOT remove: libwifisoncfg, libhyficommon (may have other consumers)
```

### 7.2 Build-time removal (OpenWrt menuconfig / QSDK)

Package exclusion in `.config` or `make menuconfig`:

```
# Deselect these (set to 'is not set'):
CONFIG_PACKAGE_qca-ezmesh=n
CONFIG_PACKAGE_qca-ezmesh-alg=n
CONFIG_PACKAGE_qca-ezmesh-cmn=n
CONFIG_PACKAGE_qca-wsplcd-map=n
CONFIG_PACKAGE_qca-wsplcd-init=n
CONFIG_PACKAGE_qca-whc-repacd-map=n
CONFIG_PACKAGE_qca-whc-repacd-init=n
CONFIG_PACKAGE_qca-whc-init=n
CONFIG_PACKAGE_qca-ieee1905-init=n
CONFIG_PACKAGE_libieee1905=n
CONFIG_PACKAGE_qca-libhyfi-bridge=n
CONFIG_PACKAGE_qca-hyctl=n
CONFIG_PACKAGE_qca-son-mem-debug=n
CONFIG_PACKAGE_qca-wifison-ext-lib=n
CONFIG_PACKAGE_qti-autorole=n
CONFIG_PACKAGE_hyfi-ui=n
CONFIG_PACKAGE_luci-hyfi=n
CONFIG_PACKAGE_luci-hyfi-advanced=n
CONFIG_PACKAGE_luci-whc=n
CONFIG_PACKAGE_luci-whc-lbd=n
CONFIG_PACKAGE_luci-whc-lbd-advanced=n
CONFIG_PACKAGE_luci-whc-lbd-diaglog=n
CONFIG_PACKAGE_luci-whc-repacd=n
CONFIG_PACKAGE_luci-whc-repacd-advanced=n

# KEEP these (required for radio/offload):
CONFIG_PACKAGE_kmod-qca-wifi-unified-profile=y
CONFIG_PACKAGE_kmod-qca-hyfi-bridge=y       # NSS ECM dependency
CONFIG_PACKAGE_kmod-emesh-sp=y              # NSS ECM dependency
CONFIG_PACKAGE_kmod-qca-nss-ecm-premium=y
CONFIG_PACKAGE_qca-cfg80211=y
CONFIG_PACKAGE_qca-hostapd=y
CONFIG_PACKAGE_qca-wpa-supplicant=y
CONFIG_PACKAGE_libwifisoncfg=y              # may be needed by qca-cfg80211
CONFIG_PACKAGE_libhyficommon=y              # dependency of libwifisoncfg
```

**Note:** `libwifisoncfg` and `libhyficommon` may be depended on by
`qca-cfg80211` or the driver package. Verify with `opkg whatdepends` before
excluding from the build.

### 7.3 Image builder exclusion

```sh
make image PACKAGES="-qca-ezmesh -qca-ezmesh-alg -qca-ezmesh-cmn \
  -qca-wsplcd-map -qca-wsplcd-init -qca-whc-repacd-map -qca-whc-repacd-init \
  -qca-whc-init -qca-ieee1905-init -libieee1905 -qca-libhyfi-bridge \
  -qca-hyctl -qca-son-mem-debug -qca-wifison-ext-lib -qti-autorole \
  -hyfi-ui -luci-hyfi -luci-hyfi-advanced -luci-whc -luci-whc-lbd \
  -luci-whc-lbd-advanced -luci-whc-lbd-diaglog -luci-whc-repacd \
  -luci-whc-repacd-advanced wmeshd"
```

---

## 8. Risk assessment

### 8.1 High-risk items

| Risk | Likelihood | Impact | Mitigation |
|---|---|---|---|
| **NSS offload breaks** (emesh_sp removed) | High if removed | WAN throughput drops to CPU forwarding (~500 Mbit/s vs. 2+ Gbit/s) | Keep kmod-emesh-sp loaded (option A). |
| **Firmware trap on MLD netdev delete** | Confirmed | Kernel panic, unit reboots | Never `iw dev <MLD> del`. Delete only link vdevs; reuse MLD. |
| **L2 loops with hyfi_bridging removed** | Medium (multi-uplink topologies) | Broadcast storm, network outage | Enable STP on br-lan, or use tree topology (single uplink per leaf). |
| **install_ezmesh reinstalls on boot** | High if init not disabled | Reverts removal | Disable `/etc/init.d/install_ezmesh` BEFORE removing packages. |
| **repacd owns Wi-Fi restart** | Medium | May fail to restart radios after a `wifi` reload if repacd scripts are removed | Test `wifi reload` after removal. The vendor `qcawificfg80211.sh` script drives actual radio init; repacd is an overlay. |
| **Site drops off VPN during disruptive tests** | Confirmed (2x during MLO testing) | Loss of management access | Ensure wired out-of-band management. Avoid UDP streams during link-kill tests. |

### 8.2 Medium-risk items

| Risk | Likelihood | Impact | Mitigation |
|---|---|---|---|
| **Clients lose steering** | Certain (ezmesh disabled) | Sticky clients on suboptimal AP | Implement wmeshd steering engine (gap #1). |
| **New APs cannot join** (no credential push) | Certain (wsplcd disabled) | Manual provisioning required | Implement DPP or a secure config push (gap #3). |
| **DFS channel avoidance not shared** | Medium | A node may switch to a DFS channel another node detected radar on | Implement avoidance-list propagation (gap #2). |

### 8.3 Low-risk items

| Risk | Likelihood | Impact | Mitigation |
|---|---|---|---|
| **QoS service priority lost** | Certain | No SAWF/SCS differentiation | Standard Linux tc/iptables for basic QoS. |
| **LuCI mesh tabs missing** | Certain | Cosmetic | wmeshd has its own status JSON. Build a custom UI if needed. |
| **1905 observer goes silent** | Certain | No 1905-observed links | nl80211 measured links are primary; observer is a fallback. |

---

## 9. Timeline estimates

All estimates assume one developer working on the Go codebase, with device
access.

| Component | Effort | Dependencies | Priority |
|---|---|---|---|
| **EasyMesh disable + verify** (stages 1-2) | Done | — | — |
| **Backhaul formation + self-heal** | Done | — | — |
| **MLO backhaul (station side)** | Done | — | — |
| **MLO backhaul (AP side automation)** | 1-2 days | hostapd `ADD bss_config` for MLD | High |
| **Channel coordination** | Done | — | — |
| **Status reporting (JSON)** | Done | — | — |
| **Package removal (stages 4-5)** | 1 day | Stages 1-2 verified, wmeshd installed | High |
| **hyfi_bridging unload + bridge testing** | 1-2 days | STP validation, loop testing | Medium |
| **Client steering engine** (802.11v BTM) | 2-3 weeks | hostapd `BSS_TM_REQ` + decision logic | High |
| **802.11k beacon reports** | 1 week | hostapd `REQ_BEACON` parsing | Medium (feeds steering) |
| **DFS avoidance propagation** | 1 week | Protocol extension (new message type) | Medium |
| **Fronthaul credential push** (DPP or custom) | 2-3 weeks | Protocol design, security review | Medium |
| **VLAN traffic separation templates** | 2-3 days | Bridge/VLAN config scripts | Low |
| **QoS / SAWF replacement** | 2-4 weeks | Linux tc integration | Low |
| **Custom QSDK build (ezmesh-free image)** | 1-2 weeks | QSDK source access, build environment | Medium |

**Total to full replacement:** approximately 8-12 weeks of focused development
after the existing done items. The highest priority items (AP-side MLO, package
removal, client steering) account for about 4-5 weeks.

---

## 10. Open-source reference implementations

### 10.1 iopsys Multi-AP (BSD-3-Clause)

Repository: `dev.iopsys.eu/multi-ap/` — `ieee1905`, `map-agent`,
`map-controller`.

- `ieee1905`: IEEE 1905.1 stack with EasyMesh support. `libieee1905.so` for
  CMDU encoding/decoding, `ieee1905d` daemon for the 1905 AL with ubus.
- `map-controller`: EasyMesh Controller conforming to WFA EasyMesh Spec 6.0.
- `map-agent`: EasyMesh Agent.
- Written in C, targeting OpenWrt. BSD-3 licensed (verify per revision).
- **Relevance:** reference for 1905 TLV formats and Multi-AP message types if
  interoperability with stock EasyMesh devices is ever needed. NOT needed for
  the wmeshd-only deployment.

### 10.2 prplMesh (prpl Foundation)

Repository: `github.com/prplfoundation/prplMesh`.

- Full EasyMesh implementation (Controller + Agent) based on open-sourced Intel
  1905.1 code. TLVF auto-generated C++ classes for 1905/Multi-AP parsing.
- Layered: 1905 transport, broker, controller, agent.
- **Relevance:** another reference implementation. Its architecture is heavier
  (C++, autotools, many dependencies) and not a good fit for a pure-Go
  replacement. Useful as a conformance reference if EasyMesh certification is
  pursued.

### 10.3 ieee1905-rs (RDK Central, Rust)

Repository: `github.com/rdkcentral/ieee1905-rs`.

- IEEE 1905 implementation in Rust, integrated into EasyMesh agents/controllers.
- **Relevance:** modern codebase, but Rust toolchain adds build complexity.
  Reference only.

---

## 11. Confidence labels

Following the project's convention from prior research documents:

| Claim | Confidence | Source |
|---|---|---|
| Package inventory on T2 | High | `inventory/t2-b.txt` opkg output |
| Driver is QCA proprietary, not ath11k | High | `lsmod` output: wifi_3_0, qca_ol, umac |
| NSS ECM depends on emesh_sp | High | opkg dependency chain in inventory |
| install_ezmesh can reinstall packages | High | DEVICE-BASELINE.md, confirmed init script |
| Firmware trap on MLD netdev delete | High | Confirmed crash, documented in memory |
| hostapd BSS_TM_REQ exists | High | hostap source, mailing list patches |
| QCA vendor subcmd 0x4a=generic, 0xc8=get/setparam | Medium | NL80211-VENDOR-MAP.md reverse-engineering |
| Standard hostapd 802.11k REQ_BEACON available | Medium | hostap source; not verified on QCA fork |
| `repacd` owns only mesh lifecycle, not radio init | Medium | partial init script analysis |
| Build-time CONFIG_PACKAGE symbols | Medium | derived from package names (standard OpenWrt convention) |

---

## Sources

- [WFA EasyMesh Technology Overview (Jan 2024)](https://www.wi-fi.org/system/files/Wi-Fi_CERTIFIED_EasyMesh_Technology_Overview_202401.pdf)
- [IEEE 1905 — Wikipedia](https://en.wikipedia.org/wiki/IEEE_1905)
- [iopsys Multi-AP / ieee1905](https://dev.iopsys.eu/multi-ap/ieee1905/-/tree/docs)
- [iopsys Multi-AP / map-controller](https://dev.iopsys.eu/multi-ap/map-controller/-/tree/devel-next)
- [prplMesh (GitHub)](https://github.com/prplfoundation/prplMesh-old)
- [prplMesh FOSDEM 2023 slides](https://archive.fosdem.org/2023/schedule/event/network_wifi_mesh/attachments/slides/5541/export/events/attachments/network_wifi_mesh/slides/5541/prplMesh_fosdem2023.pdf)
- [hostapd Multi-AP README](https://github.com/s0lst1c3/hostap-owe/blob/master/hostapd/README-MULTI-AP)
- [hostapd Multi-AP patches (OpenWrt)](https://git.openwrt.org/openwrt%2Fopenwrt/commit/?id=2e0f41e73a93e8fa8b74f053e638f05247ee9113)
- [hostapd BSS_TM_REQ patch](https://gfiber.googlesource.com/vendor/opensource/hostap/+/a30dff07fb18421551405bb5c41814675d9436e8%5E%21)
- [hostapd DPP README](https://gitea.auro.re/jeltz/hostap/raw/commit/0030590fb3337cd0667775c63c8eef2d39012db3/wpa_supplicant/README-DPP)
- [qca-vendor.h (w1.fi reference)](https://w1.fi/wpa_supplicant/devel/qca-vendor_8h.html)
- [qca-vendor.h (hostap-ct)](https://github.com/greearb/hostap-ct/blob/master/src/common/qca-vendor.h)
- [Qualcomm Wi-Fi Software Architecture](https://docs.qualcomm.com/doc/80-80022-14/topic/wlan_sw_overview.html)
- [ath11k documentation](https://wireless.docs.kernel.org/en/latest/en/users/drivers/ath11k.html)
- [QSDK SPF 11.5 Release Notes](https://pdfcoffee.com/80-19559-4-qca-networking-2021spf115-csu1-release-notes-pdf-free.html)
- Internal: `research/NL80211-VENDOR-MAP.md`, `research/BINARY-ANALYSIS.md`, `research/DEVICE-BASELINE.md`, `research/QSDK-EASYMESH-T2-INTEGRATION.md`, `research/VENDOR-IPC.md`, `research/BACKHAUL-FORMATION.md`

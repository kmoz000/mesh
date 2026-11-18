# WantasticMesh — Documentation

WantasticMesh is a compact, GPL-3.0 Go control plane for multi-radio Qualcomm
routers, developed and measured on the **T2** (IPQ9574). It forms and supervises
a WPA3-SAE Wi-Fi 7 backhaul between nodes, carries authenticated topology and
telemetry over an encrypted link-layer protocol, and computes channel and
self-heal decisions for the mesh. It is a single static binary with no cgo and
no module dependencies, and it never edits the router's wireless configuration.

[Technical paper (PDF)](papers/WantasticMesh-T2-Technical-Paper.pdf) ·
[Feature matrix](FEATURES.md) ·
[Security model](SECURITY.md) ·
[Releases](RELEASES.md) ·
[Wi-Fi 7 backhaul](WIFI7.md) ·
[Kernel stack reference](custom-kernel-stack.md)

- [Requirements](#requirements)
- [Install](#install)
- [Architecture](#architecture)
- [Backhaul formation](#backhaul-formation)
- [Telemetry & coordination](#telemetry--coordination)
- [GPS distance‑aware topology](#gps-distanceaware-topology)
- [Installer & safety](#installer--safety)
- [Test results](#test-results)
- [License & boundaries](#license--boundaries)

---

## Requirements

**To install**

| | requirement |
|---|---|
| Device | Qualcomm T2 (IPQ9574) or a similar AArch64 IPQ router with an OpenWrt/QSDK userland, **procd** and **UCI** |
| CPU/libc | `aarch64`; the shipped binary is static and runs on musl and glibc |
| Access | `root` on the device (the daemon opens packet and netlink sockets and creates vdevs) |
| Radios | a 6 GHz radio for the backhaul; the other radios stay production APs |
| Runtime interfaces | Linux `nl80211`, a running `hostapd` and `wpa_supplicant` with control sockets, and the platform's kernel and firmware Wi-Fi stack |

**To run a network**

| | requirement |
|---|---|
| Network key | one shared 32-byte key, identical on every node; the WPA3-SAE backhaul password is derived from it |
| Control keys | one independently generated 32-byte key per leaf at `/etc/wmeshd/control.key`; matching entries live only in the root's mode-600 allowlist |
| Roles | exactly one **root** (controller); every other node a **leaf** (agent) |
| Backhaul AP | a WPA3-SAE BSS on the root's 6 GHz radio, configured in hostapd; leaves join it as stations |
| GPS (optional) | the board's GPS with a vendor daemon publishing the fix to a text file |

**To build from source** (optional — a prebuilt binary ships in `install/bin/`)

- Go 1.24 or newer. `tools/build.sh install/bin/wmeshd-aarch64` builds the
  Linux/AArch64 binary with `CGO_ENABLED=0`; it needs no vendor SDK, sysroot,
  C compiler or target shared libraries. `go test ./...` runs on any host.

---

## Install

### 1. Put the binary on each node

One line on the device:

```sh
curl -fsSL https://wmesh.wantastic.app/install/get.sh | sh
```

`wget -qO- https://wmesh.wantastic.app/install/get.sh | sh` works on firmware
without `curl`. The installer downloads the ARM64 release, verifies its
checksum, installs `/usr/bin/wmeshd`, writes a default `/etc/wmesh/wmesh.conf`
if none exists, and installs a procd service that stays disabled until the
configuration is complete. `sh get.sh --uninstall` reverses it.

From a clone, `sh install/install.sh` installs the bundled binary and a
UCI-driven service, printing the `/etc/config/wireless` checksum before and
after and aborting if they differ. `./install/deploy.sh root@NODE1 root@NODE2 ...`
pushes the same installer to a fleet; for firmware that needs legacy SSH
algorithms, set `SSH`/`SCP` (and `SSHPASS`) first as described in the header
of `install/deploy.sh`.

### 2. Provide the keys

One shared 32‑byte network key (64 hex), identical on every node:

```sh
mkdir -p /etc/wmeshd
printf '%s' '<64-hex-network-key>' > /etc/wmeshd/net.key
chmod 600 /etc/wmeshd/net.key
```

On each leaf, a separate random 32-byte control key that is never reused on
another leaf:

```sh
printf '%s' '<unique-64-hex-control-key>' > /etc/wmeshd/control.key
chmod 600 /etc/wmeshd/control.key
```

### 3. Configure the role

With the hosted installer, the service reads `/etc/wmesh/wmesh.conf`:

```sh
# every node
WMESH_NET=<16-hex-network-id>
WMESH_ID=<32-hex-node-id>
WMESH_STATUS=/tmp/wmesh-status.json

# root (controller)
WMESH_ROLE=controller
WMESH_AGENTS=/etc/wmeshd/agents.txt

# leaf (agent)
WMESH_ROLE=agent
WMESH_CONTROLLER_ID=<32-hex-root-node-id>
WMESH_KEY_FILE=/etc/wmeshd/control.key
WMESH_BACKHAUL_SSID=wmesh-bh          # enables the wireless backhaul
WMESH_BACKHAUL_RADIO=wifi2            # the 6 GHz radio
WMESH_BACKHAUL_KEY_FILE=/etc/wmeshd/net.key
WMESH_BACKHAUL_FREQ=6595              # optional (channel 129)
WMESH_BACKHAUL_BSSID=<root-AP-bssid>  # optional lock
WMESH_GPS=1                           # optional GPS distance sync
```

With the repository installer, the same settings live in UCI. **Root** (one
per network): allowlist each leaf as `<node-id> <key-id> <control-key>`; key
ID 1 is the default. The allowlist is a controller keystore and stays mode 600:

```sh
uci set wmesh.global.role='root'
uci set wmesh.global.net='<16-hex-network-id>'
uci set wmesh.global.id='<32-hex-root-node-id>'
printf '%s\n' '<32-hex-leaf-node-id> 1 <unique-64-hex-control-key>' > /etc/wmeshd/agents.txt
chmod 600 /etc/wmeshd/agents.txt
```

**Leaf** (every other node):

```sh
uci set wmesh.global.role='relay'
uci set wmesh.global.net='<16-hex-network-id>'
uci set wmesh.global.id='<32-hex-leaf-node-id>'
uci set wmesh.global.controller_id='<32-hex-root-node-id>'
uci set wmesh.global.key_file='/etc/wmeshd/control.key'
uci set wmesh.global.backhaul_ssid='wmesh-bh'         # enables the wireless backhaul
uci set wmesh.global.backhaul_radio='wifi2'           # the 6 GHz radio
uci set wmesh.global.backhaul_key_file='/etc/wmeshd/net.key'
uci set wmesh.global.backhaul_bssid='<root-AP-bssid>' # optional lock
uci set wmesh.global.backhaul_freq='6595'             # optional (channel 129)
uci set wmesh.global.backhaul_4addr='1'               # optional: four-address station for bridging
uci set wmesh.global.gps='1'                          # optional GPS distance sync
```

**Multi-link backhaul** (Wi-Fi 7 MLO, one association over both 6 GHz radios).
Add these on a leaf; the single link above stays configured as the fallback:

```sh
uci set wmesh.global.backhaul_mlo_ssid='wmesh-mlo'
uci set wmesh.global.backhaul_mlo_radios='wifi2,wifi3'
uci set wmesh.global.backhaul_mlo_freqs='6595,5955'
```

**Standard multi-hop alternative** (root and every relay, instead of
`backhaul_ssid`, on drivers that advertise `mesh point` mode). The daemon
creates only a runtime mesh vdev; the kernel performs 802.11s/HWMP forwarding:

```sh
uci set wmesh.global.mesh_id='wantastic-mesh'
uci set wmesh.global.mesh_radio='wifi2'
uci set wmesh.global.mesh_freq='6595'
uci set wmesh.global.mesh_if='wmesh0'
uci set wmesh.global.mesh_forwarding='1'
uci set wmesh.global.mesh_bridge='br-lan'  # optional: carry LAN L2 traffic
```

All nodes use the same mesh ID, frequency and network key. Attaching the mesh
interface to `br-lan` extends the LAN broadcast domain across every mesh node,
so do not also cable two mesh nodes into the same Layer-2 network unless
bridge STP is configured.

### 4. Enable and start (every node)

```sh
uci set wmesh.global.enabled='1'
uci commit wmesh
/etc/init.d/wmeshd start
```

### 5. Verify

```sh
cat /tmp/wmesh-state.txt           # root: nodes, radios, measured links, GPS/distance
cat /tmp/wmesh-status.json         # any node: machine-readable status
iw dev wmbhsta0 link               # leaf: "Connected to <root AP>  signal -44 dBm"
wmeshd backhaul status -if wmbhsta0  # leaf: association state, negotiated PHY, cipher
wmeshd mesh status -if wmesh0      # 802.11s mode: state and direct peers
```

### Uninstall

```sh
sh install/uninstall.sh       # stops the daemon, removes the runtime backhaul + service
```

The wireless (PTMP) AP configuration is never touched; the uninstaller
re‑checks the checksum to prove it.

---

## Architecture

WantasticMesh is an independent policy and telemetry coordinator. It runs
beside the platform's radio stack and talks to it only through standard
interfaces: nl80211 for radio inventory, station metrics and vdev lifecycle;
the hostapd and wpa_supplicant control sockets for association, events and
channel switches; AF_PACKET for its own control protocol.

<figure><picture><source media="(max-width: 640px)" srcset="diagrams/mesh-topology-mobile.svg"><img src="diagrams/mesh-topology.svg" alt="WAN, root and leaf routers, Wi-Fi backhaul, and WantasticMesh control channel" width="1200"></picture><figcaption>Reference architecture: a root with WAN uplink, leaves joined over the 6 GHz backhaul, and the WantasticMesh control overlay.</figcaption></figure>

<figure><img src="diagrams/wifi-coverage.svg" alt="Illustrative building floor plan and schematic Wi-Fi coverage zones" width="1000"><figcaption>Schematic coverage zones; colors illustrate roles, not measured RF data.</figcaption></figure>

- The **control protocol** runs directly on Ethernet frames (EtherType
  `0x88B5`) with link-layer multicast discovery. Every datagram is
  AES‑256‑GCM encrypted and challenge‑authenticated; a report carries the
  node's radios, measured links with RSSI, and optional GPS position.
- The **controller** keeps a last-known-good graph that survives silence and
  runs a channel‑planning and self‑heal engine. It computes directives and
  publishes them in the status JSON; each agent applies only its own.
- The **backhaul key** is derived from the shared network key
  (`HMAC‑SHA256(key, "WMSH‑v0‑backhaul")`), so both ends compute the same
  WPA3‑SAE password with nothing exchanged over the air: no DPP, WPS or
  onboarding step.

---

## Backhaul formation

A leaf forms its backhaul as a station link to the root's WPA3-SAE BSS. AP and
managed modes are all the driver needs; the path does not depend on 802.11s
mesh-point support.

```mermaid
sequenceDiagram
  participant Agent as wmeshd (leaf)
  participant NL as nl80211
  participant Supp as wpa_supplicant (global)
  participant AP as root wmesh-bh AP
  Agent->>NL: NEW_INTERFACE (iftype=managed) → create STA vdev
  Agent->>Supp: INTERFACE_ADD sta
  Agent->>Supp: SET_NETWORK ssid / key_mgmt=SAE / sae_password / ieee80211w=2
  Agent->>Supp: ENABLE_NETWORK
  Supp->>AP: SAE auth + 4-way (6 GHz H2E)
  AP-->>Supp: associated
  Agent->>NL: SET_POWER_SAVE off; GET_STATION (by MAC) → RSSI, PHY rate
```

The STA is a **runtime** vdev: it disappears on daemon stop or reboot, so
nothing persistent is written to the radio configuration. Formation is
asynchronous (it never blocks the daemon's event loop) and self‑healing: the
agent reconciles the link every tick, re-forms it when it drops, and adopts an
existing link on daemon restart without losing a packet. Power save is
disabled on the station whenever a link is formed or adopted, which holds the
controller-to-agent round trip at about 2 ms.

In multi-link mode the agent creates one station link per configured radio
and joins them into a single 802.11be association. Each link scans only its
own channel, which halves rejoin time after a deauthentication. The agent
deletes only the links and reuses the multi-link device.

---

## Telemetry & coordination

```mermaid
graph LR
  R["radios<br/>(nl80211 GET_WIPHY / GET_INTERFACE)"] --> RPT
  L["measured links<br/>(GET_STATION by MAC → RSSI)"] --> RPT
  P["GPS position"] --> RPT
  RPT["agent report"] --> CTRL["controller graph"]
  CTRL --> PLAN["coordination engine"]
  PLAN --> CH["channel plan<br/>(backhaul respected)"]
  PLAN --> HEAL["self-heal<br/>(rejoin / reform / relocate)"]
```

Each measured link carries a real RSSI; the backhaul link is flagged so the
engine treats a node with a live backhaul as healthy and never retunes a
backhaul radio. The controller also subscribes to nl80211 multicast events and
the hostapd event stream, so station arrivals, channel-switch completions and
DFS events reach it without polling.

---

## GPS distance‑aware topology

Optional (`gps='1'` / `WMESH_GPS=1`). The board's GPS is read from the fix the
vendor daemon publishes; wmeshd does not take over the GPS UART. Each node
reports a compact fixed‑point position and the controller computes inter‑node
distance, accurate to 1 m on known 1 km and 1° baselines.

```mermaid
stateDiagram-v2
  [*] --> NoGPS: feature off
  [*] --> Present: WMESH_GPS=1, no satellite lock
  Present --> Fix: lock acquired
  Fix --> Present: lock lost
  NoGPS: no position reported
  Present: position reported, fix=false
  Fix: position reported, fix=true → distance usable
```

---

## Installer & safety

```mermaid
flowchart TD
  A["install.sh"] --> B["checksum /etc/config/wireless (before)"]
  B --> C["copy binary + procd service + default UCI (disabled)"]
  C --> D["checksum /etc/config/wireless (after)"]
  D --> E{before == after?}
  E -- yes --> F["OK: AP config untouched"]
  E -- no --> G["ABORT"]
```

The installer and daemon are **additive only**: they never edit
`/etc/config/wireless`, never run `wifi`, never reboot. The wireless backhaul
is a runtime interface. Uninstall stops the daemon, removes the runtime vdev
and the service, and leaves the AP configuration untouched (it re‑checks the
checksum). On every hardware run recorded below, `/etc/config/wireless` was
byte-identical before and after.

---

## Test results

### Validation on two three-node test meshes

Both suites run the real `wmeshd` binary as one controller and two agents and
check each case against a limit written into the script. The controller flags
a node failed after 6 s of silence (the default is 30 s). Every case passed in
every one of six runs.

*Simulated links* (`tools/mesh3-validate.py`, Docker; 24 cases). Containers
joined by virtual links with injected loss and delay. No radios: this isolates
the control protocol.

| Event | Median | Range | Limit |
|---|---|---|---|
| Mesh forms by multicast discovery | 0.4 s | 0.2–0.6 s | 10 s |
| Node dies → flagged stale | 5.3 s | 4.1–6.1 s | 11 s |
| Node restarts → new boot verified | 0.3 s | 0.2–0.4 s | 10 s |
| Controller restarts → both agents back | 1.5 s | 1.0–1.6 s | 10 s |
| Relay node returns → it and the node behind it are back | 0.9 s | 0.3–1.2 s | 10 s |

- 30% loss each way, 150 ms delay, and a lossy second hop raised no false alarm.
- A wrong-key impostor and an unknown node id were ignored.
- Replayed traffic did not roll a restarted node back or keep a dead one
  alive; announces delivered only after their sender died did not revive it;
  a flood of recorded announces from old boots did not disturb a live node.

*Simulated 6 GHz radios* (`tools/vlab/vlab.py`, QEMU; 13 cases). An OpenWrt
24.10 virtual machine with six `mac80211_hwsim` radios and three OpenWrt
containers, each holding a low-band and a high-band 6 GHz radio. The access
points are stock `hostapd` under WPA3-SAE; the station links are created and
kept by `wmeshd`. No wire joins the nodes, so the control plane rides the
radio links and the leaf is two radio hops from the controller. The simulated
channel is ideal, so these times are a floor for real hardware.

| Event | Median | Range | Limit |
|---|---|---|---|
| Agents start → both radio hops form, both verified | 2.5 s | 2.0–2.5 s | 20 s |
| Leaf deauthenticated by its AP → traffic flows again | 1.6 s | 1.6–2.4 s | 10 s |
| Leaf station interface destroyed → link rebuilt | 2.3 s | 1.9–3.0 s | 10 s |
| Leaf supplicant killed and respawned → link rebuilt | 3.0 s | 2.9–3.0 s | 10 s |
| Root AP restarts → both agents fresh | 2.2 s | 1.4–3.0 s | 10 s |
| Relay node restarts → both hops form, leaf reachable | 1.5 s | 1.0–2.6 s | 20 s |

- The controller saw each backhaul as a measured link with signal strength,
  and each radio on its real band and channel.
- Restarting the leaf's daemon lost no ping: it adopts the existing link.

Summaries: [`validation/mesh3-results.json`](validation/mesh3-results.json),
[`validation/vlab-results.json`](validation/vlab-results.json).

### Two T2 routers, single 6 GHz link (2026-11-16)

The same build on hardware (IPQ9574, kernel 5.4.213), one unit as controller
and one as agent, with the control plane riding the 6 GHz backhaul: channel
129 (6595 MHz), 160 MHz, Wi-Fi 7 EHT, four spatial streams, WPA3-SAE.

| Event | Result |
|---|---|
| Controller verifies the agent over the radio | 5 radios with band and channel, backhaul link measured at −44 dBm, no heal directive |
| AP deauthenticates the station (5 trials) | link back in 0.36–0.41 s, traffic back in 0.38–1.47 s |
| Station interface destroyed (6 trials) | rebuilt and re-associated in 1.4–3.0 s, median 2.4 s |
| Agent daemon restarted (3 trials) | 0 of 70 pings lost each time |
| Round trip, controller → agent | 1.7 / 2.0 / 2.9 ms (min / mean / max) |
| iperf3 TCP, 1 to 8 streams, both directions | 1,273–1,568 Mbit/s, 0 retransmits |
| Radio counters across those runs | 2–5% of frames retried and delivered; 0 failed, 0 dropped, 0 errors |

Throughput is bounded by the routers' CPUs, which ran iperf3 themselves.
Disabling the driver's own power-save mode on the station is what holds the
round trip at 2 ms; with it on, round trips reached 115 ms.

### Two T2 routers, multi-link backhaul (2026-11-17)

Both 6 GHz radios joined into one Wi-Fi 7 multi-link association (5955 MHz and
6595 MHz, 160 MHz each, WPA3-SAE, simultaneous transmit and receive). The
station side is created, joined and supervised by `wmeshd`; the access point
side is configured in the running hostapd.

| Event | Result |
|---|---|
| iperf3 TCP, 8 streams, both directions | 1,930–2,872 Mbit/s (single link: 1,416–1,568) |
| iperf3 TCP, 1 stream | 1,004–1,226 Mbit/s: one CPU core is the limit |
| Share of frames on the upper link | 46–50% in every run |
| Radio counters | 1.0–2.5% of frames retried; 0 failed, 0 dropped |
| AP deauthenticates the station (6 trials) | both links back in 0.5 s; traffic back in 1.4–1.5 s (4) or 2.9–3.0 s (2) |
| One AP link disabled | association drops and re-forms once both AP links are up |

- Each station link scans only its own channel: rejoin 0.53 s against 1.75 s
  with a full-band scan.
- Traffic returns about 1 s after the radios because the vendor `hostapd`
  repeats the first handshake message only after a fixed 1 s.

Full data: [`validation/t2-hardware-2026-11-16.json`](validation/t2-hardware-2026-11-16.json),
[`validation/t2-mlo-2026-11-17.json`](validation/t2-mlo-2026-11-17.json).

### Automated tests

`go test ./...` runs 360 tests and 22 benchmarks across 22 packages: protocol
codec and fuzzing, controller/agent exchange, coordination and self‑heal, GPS
parsing and distance, backhaul command building, nl80211 and hostapd event
parsing, steering frames, and the kernel-module clients.

---

## License & boundaries

WantasticMesh's userspace source is licensed under the GPL-3.0; the kernel
modules under `kernel/` are GPL-2.0. It is a clean-room implementation over
standard Linux and daemon interfaces and contains no third-party binaries.

Linux, the router firmware, Wi-Fi firmware and driver, hostapd, wpa_supplicant
and other separately distributed runtime components retain their own
licenses. The WantasticMesh license does not grant rights to those components.

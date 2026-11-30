# mesh — Documentation

A compact, GPL-3.0-licensed Go control plane for Qualcomm **T2** routers.
wmeshd provides challenge-bound topology policy, self-healing, and telemetry
over a 6 GHz 802.11be backhaul. It can only activate radio features that the
installed driver exposes.

> **T2 capability status (2026-11-12):** the supplied T2 firmware does not
> advertise the Linux `mesh point` mode, so WantasticMesh's 802.11s/HWMP path
> is unavailable on these devices. The validated path uses AP/STA backhaul on
> 6 GHz with WPA3-SAE. Ten-hop and strict TDMA performance are research
> targets without physical validation. See
> [T2 architecture and validation paper](papers/WantasticMesh-T2-Technical-Paper.pdf).

## Technical paper and release scope

[Download the paper (PDF)](papers/WantasticMesh-T2-Technical-Paper.pdf) ·
[Release and platform guide](RELEASES.md) ·
[Wi-Fi 7 readback guide](WIFI7.md)

The initial release targets **T2 and similar AArch64 Qualcomm IPQ devices**.
Other architecture builds remain development targets. The paper is written as a
research paper: the protocol design, its security argument, the failure
detector, and an evaluation on a three-node test mesh and on two T2 routers,
followed by the limits of that evidence. It asserts no multi-hop throughput
and no radio recovery time.


## Wi-Fi 7 and benchmark evidence

The earlier T2 test record reports **EHT160** and AP station mode
**11BEA_EHT160 4×4**. The current dashboard's “Probable / 802.11ax” label is
not sufficient to identify the present association. The engineering candidate
adds explicit supplicant generation readback to `wmeshd backhaul status`;
missing telemetry stays unknown. See the [Wi-Fi 7 guide](WIFI7.md).

Close placement and a 160 MHz channel do not force HE or prove EHT. The displayed
480 Mbps capacity and 10 m range are estimates. Qualification uses actual traffic
across the radio link and records negotiated mode at both peers.

| Qualification | Evidence required |
|---|---|
| Two-node baseline | wmeshd controller and agent under identical RF and traffic settings |
| Alternate-path recovery | Four-node diamond, controlled failures, outage and loop measurements |
| Ten-hop forwarding | Eleven physical nodes; application goodput, latency and loss across the chain |
| Performance | Repeated trials; p50/p95/p99 latency, jitter, loss, retries, airtime, CPU and RSS |
| Release | Firmware/driver identity, source and binary hashes, raw results, rollback and acceptance thresholds |

The [paper](papers/WantasticMesh-T2-Technical-Paper.pdf) documents the proposed
30-second warm-up, 180-second measurement and at least five repetitions per
condition. No unmeasured throughput uplift or ten-hop capacity is claimed.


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
| Device | Qualcomm T2 (IPQ9574), OpenWrt/QSDK userland with **procd** and **UCI** |
| CPU/libc | `aarch64`, **musl** (the shipped binary is `aarch64/musl`) |
| Access | `root` on the device (daemon opens packet/netlink sockets, creates vdevs) |
| Radios | a 6 GHz radio for the backhaul (others may stay production APs) |
| Runtime interfaces | Linux `nl80211`, a running `hostapd`/`wpa_supplicant` control socket, and the platform's kernel/firmware Wi-Fi stack |

**To run a network**

| | requirement |
|---|---|
| Wireless key | required only for the experimental standalone backhaul paths; the current T2 integration should use the existing vendor-managed backhaul |
| Control keys | one independently generated 32-byte key per leaf at `/etc/wmeshd/control.key`; matching entries live only in the root's mode-600 allowlist |
| Roles | exactly one **root** (controller); every other node a **leaf** (agent) |
| Root AP | wmeshd manages the T2 6 GHz backhaul via AP/STA setup; `wmesh-bh` standalone path requires validation of the current adapters |
| GPS (optional) | the board's GPS; a vendor daemon publishing the fix to a text file. Enables distance‑aware features |

---

## Install

### Quick install (one line)

On the device:

```sh
curl -fsSL https://aiwifimesh.wantastic.app/install/get.sh | sh
```

No `curl`? Most OpenWrt firmware ships `wget` or `uclient-fetch`:

```sh
wget -qO- https://aiwifimesh.wantastic.app/install/get.sh | sh
```

The installer detects the platform, verifies the release archive and binary,
and registers the service (procd on OpenWrt, systemd elsewhere). It writes a
disabled default `/etc/config/wmesh` on OpenWrt or `/etc/wmesh/wmesh.conf` on
other Linux hosts only when no config exists. It never edits
`/etc/config/wireless` or installs kernel modules.

Flags: `--uninstall` removes the installed `cameshd` binary and service after
confirmation, while retaining any pre-existing legacy `wmeshd` binary;
`--no-service` skips service setup.

### Manual install

```sh
wget https://github.com/kmoz000/mesh/releases/latest/download/cameshd-linux-arm64.tar.gz
tar xzf cameshd-linux-arm64.tar.gz
install -m 0755 bin/cameshd /usr/sbin/cameshd
cp files/etc/init.d/wmeshd /etc/init.d/ && chmod 0755 /etc/init.d/wmeshd
cp files/etc/config/wmesh /etc/config/wmesh
```

For older T2 firmware needing legacy SSH algorithms, set `SSH`/`SCP` (and
`SSHPASS`) first — see the header of `install/deploy.sh`.

Release tarballs are built for: `arm64`, `armv7`, `armv5`, `mips`, `mipsle`,
`mips64`, `mips64le`, and `amd64`.

### 2. Provide wireless and control keys

One shared 32‑byte key (64 hex), identical on every node:

```sh
printf '%s' '<64-hex-network-key>' > /etc/wmeshd/net.key
chmod 600 /etc/wmeshd/net.key
```

On each leaf, provision a separate random 32-byte control key. Never reuse it
on another leaf:

```sh
printf '%s' '<unique-64-hex-control-key>' > /etc/wmeshd/control.key
chmod 600 /etc/wmeshd/control.key
```

### 3. Configure the role

**Root** (one per network — the controller/portal). Use explicit node IDs and
allowlist each leaf as `<node-id> <key-id> <that-leaf-control-key>`; key ID 1
is the default. The allowlist is a controller keystore and must remain mode 600:

```sh
uci set wmesh.global.role='root'
uci set wmesh.global.net='<16-hex-network-id>'
uci set wmesh.global.id='<32-hex-root-node-id>'
printf '%s\n' '<32-hex-leaf-node-id> 1 <unique-64-hex-control-key>' > /etc/wmeshd/agents.txt
chmod 600 /etc/wmeshd/agents.txt
```

**Leaf** (every other node — an agent that forms the backhaul):

```sh
uci set wmesh.global.role='relay'
uci set wmesh.global.net='<16-hex-network-id>'
uci set wmesh.global.id='<32-hex-leaf-node-id>'
uci set wmesh.global.controller_id='<32-hex-root-node-id>'
uci set wmesh.global.controller_addr='<root-ip>'      # optional, for routed backhauls
uci set wmesh.global.backhaul_ssid='wmesh-bh'         # enables the wireless backhaul
uci set wmesh.global.backhaul_radio='wifi2'           # the 6 GHz radio
uci set wmesh.global.backhaul_bssid='<root-AP-bssid>' # optional lock
uci set wmesh.global.backhaul_freq='6595'             # optional (channel 129)
uci set wmesh.global.gps='1'                          # optional GPS distance sync
```

**Standard multi-hop alternative** (set these on the root and every relay,
instead of `backhaul_ssid`). The daemon creates only a runtime mesh vdev; the
kernel performs 802.11s/HWMP forwarding:

```sh
uci set wmesh.global.mesh_id='wantastic-mesh'
uci set wmesh.global.mesh_radio='wifi2'
uci set wmesh.global.mesh_freq='6595'
uci set wmesh.global.mesh_if='wmesh0'
uci set wmesh.global.mesh_forwarding='1'
uci set wmesh.global.mesh_bridge='br-lan'  # optional: carry LAN L2 traffic
```

All nodes must use the same mesh ID, frequency, and network master key. Test
the radio/firmware's mesh-point support without `mesh_bridge` first; attaching
to `br-lan` extends the LAN broadcast domain across every mesh node. Do not
also cable two mesh nodes into the same Layer-2 network unless bridge STP and
its failure behavior have been deliberately configured and tested.

### 4. Enable and start (every node)

```sh
uci set wmesh.global.enabled='1'
uci commit wmesh
/etc/init.d/wmeshd start
```

### 5. Verify

```sh
cat /tmp/wmesh-state.txt      # on the root: nodes, radios, measured links, GPS/distance
iw dev wmbhsta0 link          # on a leaf: "Connected to <root AP>  signal -44 dBm"
wmeshd mesh status -if wmesh0 # in 802.11s mode: state and direct peers
```

### Uninstall

```sh
sh install/uninstall.sh       # stops the daemon, removes the runtime backhaul + service
```

The wireless (PMTP) AP config is never touched; the uninstaller re‑checks the
checksum to prove it. The root's `wmesh-bh` AP is stood up once per network — see
[Backhaul formation](#backhaul-formation).

---

## Architecture

The diagram shows a two-node deployment. The wmeshd controller manages
topology, issues challenges, and runs the self-heal engine. Each agent
reports measured links and applies only its own directives. The
challenge-bound control channel runs alongside the 6 GHz data path.

<figure><picture><source media="(max-width: 640px)" srcset="diagrams/mesh-topology-mobile.svg"><img src="diagrams/mesh-topology.svg" alt="WAN, wmeshd controller and agent, 6 GHz 802.11be backhaul, and challenge-bound control path" width="1200"></picture><figcaption>Reference architecture. Actual device roles and active links require readback.</figcaption></figure>

<figure><img src="diagrams/wifi-coverage.svg" alt="Illustrative building floor plan and schematic Wi-Fi coverage zones" width="1000"><figcaption>Illustrative heatmap only; colors are not measured RF data.</figcaption></figure>

- The **report** is AES‑256‑GCM encrypted and challenge‑authenticated; it carries
  the node's radios, measured links (with RSSI), and optional GPS position.
- The **WantasticMesh controller** keeps a last-known-good graph that survives silence and runs
  a channel‑planning + self‑heal engine. It computes; each agent applies only its
  own directives.
- In the experimental standalone backhaul mode, the **backhaul key** is derived from the shared network key
  (`HMAC‑SHA256(key, "WMSH‑v0‑backhaul")`), so both ends compute the same WPA3‑SAE
  password with nothing exchanged over the air — no DPP/WPS/onboarding.

---

## Experimental standalone backhaul formation

This section describes the standalone AP/STA path. AP and managed modes are
advertised on T2; the current pure-Go interface creation, association, and
four-address forwarding still require device validation. This path does not
require 802.11s mesh-point support.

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
  Agent->>NL: GET_STATION (by MAC) → RSSI, PHY rate
```

The STA is a **runtime** vdev: it disappears on daemon stop or reboot, so nothing
persistent is written to the radio config. Formation is asynchronous (it never
blocks the daemon's event loop) and self‑healing (re‑formed on each tick if the
link drops).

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
backhaul radio.

---

### Experimental client steering

On qualified test APs, set `wmesh.global.steering=1` and put the exact
client-facing AP netdev names in `wmesh.global.steering_interfaces`.
Both daemon roles use these settings. Configure same-SSID peers in hostapd's
neighbor database. The worker checks one client per 15-second pass. It
requires a protected, authorized association at least 60 seconds old,
advertised BSS transition support and fresh client measurements showing at
least 6 dB gain. After hostapd accepts an invitation the worker waits five
minutes before reconsidering that client. Read `kernel_stack.steering` in
status JSON for evaluations, invitations and observed client responses.
Confirm target authorization and traffic separately. [Qualification results](validation/openwrt-client-roaming-2026-11-29.md)

## GPS distance‑aware topology

Optional (`WMESH_GPS=1`). The board's GPS is read from the fix the vendor daemon
publishes (wmeshd does not take over the GPS UART). Each node reports a compact
fixed‑point position; the controller computes inter‑node distance.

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

Planned distance‑aware decisions: RSSI‑vs‑path‑loss sanity, nearest‑good‑backhaul
ranking, moved‑node detection, and distance‑based channel‑planning adjacency.

---

## Installer & safety

```mermaid
flowchart TD
  A["install.sh"] --> B["checksum /etc/config/wireless (before)"]
  B --> C["copy binary + procd service + default UCI (disabled)"]
  C --> D["checksum /etc/config/wireless (after)"]
  D --> E{before == after?}
  E -- yes --> F["OK: AP config untouched"]
  E -- no --> G["ABORT: must never happen"]
```

The installer and daemon are **additive only**: they never edit
`/etc/config/wireless`, never run `wifi`, never reboot. The wireless backhaul is
a runtime interface. Uninstall stops the daemon, removes the runtime vdev and the
service, and leaves the AP config untouched (it re‑checks the checksum).

---

## Test results

Measured on two T2 units (IPQ9574, kernel 5.4.213); node addresses and identifiers
are omitted.

> The RF results below were recorded with the earlier adapter build. The new
> dependency-free Go netlink/control-socket implementation is wire-compatible
> by construction and covered by parser/build tests, but must be revalidated on
> both T2 devices before production rollout.

**Wireless backhaul (end to end)**
- Leaf STA vdev created at runtime; associated to the root `wmesh-bh` AP over
  6 GHz WPA3‑SAE (CCMP + BIP), **signal −44/−45 dBm**, EHT160 4×4,
  PHY rates ≈ 730 / 3810–6435 Mbit/s.
- Confirmed from both ends (leaf `wpa_state=COMPLETED`; root station table shows
  the leaf authorized). Data path verified on an isolated subnet that can only
  traverse the RF link: **4/4 pings, 0% loss, ~5 ms**.

**Controller sees the backhaul as a measured link**
- Before: `links=0`. After: `links=1`, a `LinkBackhaul` record at **−44 dBm** on
  the 6 GHz radio, and the coordination engine emits **0 heals** (node healthy).

**Compiled daemon + installed service**
- `wmeshd backhaul form/status/down` form and tear down the link in‑process.
- Installed via procd: the service read UCI, launched the agent, and formed the
  backhaul automatically — `Connected to wmesh-bh, −45 dBm`.
- The link survives the daemon exiting and is re‑formed if it drops.

**GPS (three states)**
- Feature off → `pos none (GPS disabled)`.
- Enabled, no satellite lock (indoors) → `pos fix=false (GPS present, no lock)`.
- A real fix + inter‑node distance requires sky view; the distance math is
  unit‑tested to within 1 m on known 1 km / 1° baselines.

**Installer safety**
- `install.sh` reported identical `/etc/config/wireless` checksums before and
  after on a live unit: AP/PMTP configuration unchanged.

**Validation on two three-node test meshes**

Both suites run the real `wmeshd` binary as one controller and two agents and
check each case against a limit written into the script. The controller was set
to call a node failed after 6 s of silence (the default is 30 s). Every case
passed in every run.

*Simulated links* (`tools/mesh3-validate.py`, needs Docker; 24 cases, six runs).
Containers joined by virtual links with injected loss and delay. No radios:
this isolates the control protocol.

| Event | Median | Range | Limit |
|---|---|---|---|
| Mesh forms by multicast discovery | 0.4 s | 0.2–0.6 s | 10 s |
| Node dies → flagged stale | 5.3 s | 4.1–6.1 s | 11 s |
| Node restarts → new boot verified | 0.3 s | 0.2–0.4 s | 10 s |
| Controller restarts → both agents back | 1.5 s | 1.0–1.6 s | 10 s |
| Relay node returns → it and the node behind it are back | 0.9 s | 0.3–1.2 s | 10 s |

- 30% loss each way, 150 ms delay, and a lossy second hop raised no false alarm.
- A wrong-key impostor and an unknown node id were ignored.
- Replayed traffic did not roll a restarted node back or keep a dead one alive;
  announces delivered only after their sender died did not revive it; a flood
  of recorded announces from old boots did not disturb a live node.

*Simulated 6 GHz radios* (`tools/vlab/vlab.py`, needs QEMU; 13 cases, six runs).
An OpenWrt 24.10 virtual machine with six `mac80211_hwsim` radios and three
OpenWrt containers, each holding a low-band and a high-band 6 GHz radio. The
access points are stock `hostapd` under WPA3-SAE; the station links are created
and kept by `wmeshd`. No wire joins the nodes, so the control plane rides the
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

- The controller saw each backhaul as a measured link with signal strength, and
  each radio on its real band and channel.
- Restarting the leaf's daemon lost no ping: it adopts the existing link.

Summaries: [`validation/mesh3-results.json`](validation/mesh3-results.json),
[`validation/vlab-results.json`](validation/vlab-results.json).

**On two T2 routers (2026-11-16)**

The same build on hardware, one unit as controller and one as agent, with the
control plane riding the 6 GHz backhaul (channel 129, 160 MHz, Wi-Fi 7, four
streams, WPA3-SAE). `/etc/config/wireless` was byte-identical before and after.

| Event | Result |
|---|---|
| Controller verifies the agent over the radio | 5 radios with band and channel, backhaul link measured, no heal directive |
| AP deauthenticates the station (5 trials) | link back in 0.36–0.41 s, traffic back in 0.38–1.47 s |
| Station interface destroyed (6 trials) | rebuilt and re-associated in 1.4–3.0 s, median 2.4 s |
| Agent daemon restarted (3 trials) | 0 of 70 pings lost each time |
| Round trip, controller → agent | 1.7 / 2.0 / 2.9 ms (min / mean / max) |
| iperf3 TCP, 1 to 8 streams, both directions | 1,273–1,568 Mbit/s, 0 retransmits |
| Radio counters across those runs | 2–5% of frames retried and delivered; 0 failed, 0 dropped, 0 errors |

- Round trip was first 1.7–115 ms: the driver's own power-save mode was dozing
  the station while the standard interface said power save was off. `wmeshd`
  now turns it off whenever it forms or adopts the backhaul link.
- Throughput is limited by the routers' CPUs, which ran iperf3 themselves.
- Still done by hand in these runs: the root's backhaul BSS, the address on
  the station interface, and a firewall rule for UDP 48213 on each unit.

**Multi-link backhaul on the same routers (2026-11-17)**

Both 6 GHz radios joined into one Wi-Fi 7 multi-link association (5955 MHz and
6595 MHz, 160 MHz each, WPA3-SAE). The station side is created, joined and
supervised by `wmeshd`; the access point side was built by hand at run time.
Enable it on an agent in `/etc/config/wmesh`; the single link stays configured
as the fallback:

```
option backhaul_mlo_ssid   'wmesh-mlo'
option backhaul_mlo_radios 'wifi2,wifi3'
option backhaul_mlo_freqs  '6595,5955'
```

| Event | Result |
|---|---|
| iperf3 TCP, 8 streams, both directions | 1,930–2,872 Mbit/s (one link: 1,416–1,568) |
| iperf3 TCP, 1 stream | 1,004–1,226 Mbit/s, no gain: one CPU core is the limit |
| Share of frames on the upper link | 46–50% in every run |
| Radio counters | 1.0–2.5% of frames retried; 0 failed, 0 dropped |
| AP deauthenticates the station (6 trials) | both links back in 0.5 s; traffic back in 1.4–1.5 s (4) or 2.9–3.0 s (2) |
| One AP link disabled | whole association lost until both AP links are restarted |

- Each station link scans only its own channel: rejoin 0.53 s against 1.75 s
  with a full-band scan. A link told to scan its partner's channel never joins.
- Traffic returns about 1 s after the radios because the vendor `hostapd`
  repeats the first handshake message only after a fixed 1 s.
- On this firmware, deleting a multi-link device reboots the router. `wmeshd`
  deletes only the links and reuses the device.
- Not yet measured: restart of an idle station, fallback to the single link
  and return, daemon restart under traffic. Not working yet: moving a node
  from its wired uplink to the mesh.

Full data: [`validation/t2-hardware-2026-11-16.json`](validation/t2-hardware-2026-11-16.json).

**Automated tests** — all packages pass (`go test ./...`): protocol codec and
fuzz, controller/agent exchange, coordination/self‑heal, GPS parse + distance,
backhaul command building.

---

## License & boundaries

WantasticMesh's project-authored userspace source is GPL-3.0 licensed. It is a
clean-room implementation over standard Linux and daemon interfaces and does
not contain third-party demo binaries or code that bypasses their limits.

Linux, the router firmware, Wi-Fi firmware/driver, hostapd, wpa_supplicant, and
other separately distributed runtime components retain their own licenses.
The WantasticMesh license does not grant rights to those components.

### Recovering a managed WPA3 station after an accepted roaming invitation

On a Linux station running cameshd, arm one bounded handoff with the current
AP and trusted target BSSIDs. The station must already be on a single
unpinned WPA3-SAE network with required PMF. The target must advertise the
same SSID and matching security in the station's scan cache.

```sh
cameshd managed-roam -socket /var/run/wpa_supplicant/sta0 \
  -source "$CURRENT_BSSID" -target "$TARGET_BSSID" -wait 30s
```

The command waits for the local supplicant to select that exact target and
send an accepting BSS transition response to the source. It then reconnects
the existing network to the target and restores the original unpinned policy.
A detached local process restores the policy if the worker exits or its
15-second recovery deadline expires. Check traffic separately from station
authorization. The command is scoped to a station the operator manages.

Some QSDK builds emit these selection messages only in the dedicated
supplicant debug stream. On that fixture, pass `-selection-log PATH` for its
already configured, root-owned 0600 debug file inside a root-owned 0700
directory. Use a dedicated process for that station. cameshd reads newly
appended records from the time it arms, without copying them to its output.

# WantasticMesh feature matrix

WantasticMesh is a GPL-3.0, clean-room Go control plane for multi-radio
Qualcomm routers. It has no cgo and no Go module dependencies, and it talks
to the platform only through standard Linux interfaces: nl80211, AF_PACKET,
and the hostapd and wpa_supplicant control sockets. Linux, hostapd,
wpa_supplicant, the Wi-Fi driver and firmware, and any forwarding fast path
remain external components under their own licenses.

## Current T2 release profile

The measured reference profile uses one 6 GHz WPA3-SAE backhaul link on two
QSDK T2 routers. Guarded candidate22 binary upgrades preserved traffic in
900/900 source-bound 100 ms probes per device. Multi-link one-survivor
forwarding, wired client failover, alternate-parent recovery, and loaded fault
performance remain experimental. The optional neural predictor is disabled on
the T2 profile because the driver does not supply the duration counters it
requires. The matrices below describe implemented capabilities; they are not
all production qualifications. See the [release critical path](https://github.com/kmoz000/mesh/blob/release/candidate13-boot-guard/docs/validation/t2-release-critical-path-2026-11-28.md).

## Control plane

| Capability | Implementation |
|---|---|
| Encrypted control protocol | AES-256-GCM over EtherType `0x88B5`; independently provisioned per-node control keys with overlap rotation; boot-bound subkeys; X25519 session keys for reports; challenge/echo replay defence in both directions |
| Discovery | Link-layer multicast on `03:57:4d:53:48:01`; neither role needs a configured peer address |
| Bounded scale | Fixed 128-agent controller and observer bounds; encrypted 128-node convergence test |
| Topology exchange | Full node snapshots, directional links with RSSI, age and confidence, stale-state handling, partition merge and reboot handling |
| Failure detection | Controller-clock liveness; a dead node is flagged within the stale TTL (default 30 s) and a restarted node is re-verified within one round trip |
| Status output | Machine-readable JSON (`/tmp/wmesh-status.json`) with radios, links, surveys, telemetry, GPS and the coordination plan; a human-readable graph file on the controller |

## Wireless backhaul

| Capability | Implementation |
|---|---|
| Runtime station link | `NL80211_CMD_NEW_INTERFACE` creates the station vdev; WPA3-SAE is configured over the wpa_supplicant global control socket; the SAE password is derived from the network key so nothing is exchanged over the air |
| Self-healing | The agent reconciles the link every tick: it forms the link when absent, re-forms it when dropped, and adopts an existing link on daemon restart without losing traffic |
| Multi-link (Wi-Fi 7 MLO) | One association over two 6 GHz radios, created and supervised at runtime; the single link remains the configured fallback |
| Power management | Power save is disabled on the backhaul station via nl80211 whenever a link is formed or adopted, holding round-trip latency at 2 ms |
| Four-address mode | Optional 4addr station for bridged backhauls |
| Firmware safety | Multi-link devices are reused rather than deleted; station links scan only their own channel |

## Radio telemetry and control

| Capability | Implementation |
|---|---|
| Station metrics | nl80211 `GET_STATION` by MAC: RSSI, bitrates, packets, retries, failures, bytes, airtime |
| Channel utilization | nl80211 `GET_SURVEY`: noise floor, busy and active time |
| Radio inventory | nl80211 `GET_WIPHY` and `GET_INTERFACE`: bands, channels, widths, modes, MLD state |
| Event streams | nl80211 multicast (`mlme`, `scan`, `regulatory`) and the persistent hostapd event socket: station connect and disconnect, channel-switch completion, DFS radar, CAC and NOP |
| Safe radio actions | Capability checks, channel/width/power validation, persisted rollback state, watchdog, hostapd CSA with `AP-CSA-FINISHED` confirmation |
| Client steering | 802.11v BSS Transition Management via hostapd `BSS_TM_REQ`, and a raw action-frame path over `NL80211_CMD_FRAME` for interfaces hostapd does not manage |
| Network identification | A 19-byte vendor information element (OUI `03:57:4D`) in beacons carries role, network ID, protocol version and capability flags |
| Airtime allocation | Opt-in point-to-multipoint airtime planner that computes bounded per-station weights and applies them with `NL80211_CMD_SET_STATION` |

## Coordination

| Capability | Implementation |
|---|---|
| Channel planning | Interference-aware channel plan across the mesh; backhaul radios are protected and never retuned |
| Self-heal directives | Rejoin, re-form backhaul and relocate directives for stale, missing and weak (−75 dBm) backhaul links, computed and published in the status JSON |
| GPS | Optional fix reporting from the board's GPS; controller-side inter-node distance accurate to 1 m on known baselines |

## Deployment

| Capability | Implementation |
|---|---|
| Additive installer | Never edits `/etc/config/wireless`, never runs `wifi`, never reboots; proves it with a checksum before and after |
| Runtime interfaces only | Backhaul vdevs disappear on stop or reboot; nothing persistent is written to the radio configuration |
| Service | procd service, disabled by default, configured through UCI (`/etc/config/wmesh`) or `/etc/wmesh/wmesh.conf` |
| Build | Static Linux/AArch64 cross-build with `CGO_ENABLED=0`; no vendor SDK, sysroot or C compiler required |

## Validation

| Suite | Coverage |
|---|---|
| `go test ./...` | 360 tests and 22 benchmarks across 22 packages: protocol codec and fuzzing, controller/agent exchange, coordination, GPS, backhaul command building, nl80211 and hostapd parsing, steering frames, kernel-module clients |
| `tools/mesh3-validate.py` | 24 cases against real daemons on a three-node container mesh: formation, failure, restart, partition, loss, delay, impostors, replay, two-hop relay |
| `tools/vlab/vlab.py` | 13 cases on simulated 6 GHz radios (`mac80211_hwsim`) with stock hostapd under WPA3-SAE: link formation, deauthentication, interface destruction, supplicant restart, AP restart, relay restart |
| T2 hardware | Two IPQ9574 routers over a real 6 GHz Wi-Fi 7 single-link backhaul: guarded candidate22 upgrade and healthy-link traffic continuity; earlier isolated radio pilots do not qualify MLO fault survival or wired client failover |

Measured results are in [DOCUMENTATION.md](DOCUMENTATION.md#test-results)
and [`validation/`](validation/).

## Scope

WantasticMesh forms and supervises the station side of the backhaul; the
backhaul access point is configured in hostapd on the root or relay. The
802.11s/HWMP path is implemented against standard Linux interfaces and runs
on drivers that advertise `mesh point` mode. Simulation establishes
control-plane behaviour; hardware runs establish radio behaviour. Hardware
qualifications and remaining tests are listed in the release critical path.

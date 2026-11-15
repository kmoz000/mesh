# WantasticMesh feature matrix

WantasticMesh is an MIT-licensed, clean-room Go userspace control plane. This
matrix distinguishes code that exists from capability proven on physical mesh
hardware. Linux, hostapd/wpa_supplicant, the Wi-Fi driver/firmware, and any
forwarding fast path remain external runtime components under their own
licenses.

## Implemented

| Capability | Implementation and evidence |
|---|---|
| Encrypted control plane | AES-256-GCM, independently provisioned per-node control keys with overlap rotation, boot-bound subkeys, X25519 session keys for reports, challenge/echo replay defence in both directions |
| Bounded scale | Fixed 128-agent controller and observer bounds; encrypted 128-node convergence test |
| Topology exchange | Full node snapshots, directional links, age/confidence, stale-state handling, partition merge and reboot tests |
| Runtime wireless backhaul | Pure-Go `NL80211_CMD_NEW_INTERFACE`, WPA3-SAE configuration over the wpa_supplicant control socket, teardown/rollback |
| Standards-based multi-hop | Secure IEEE 802.11s/HWMP lifecycle is implemented but unavailable on the current T2 driver, which does not advertise `mesh point`; keep capability-gated |
| Radio/link telemetry | Pure-Go standard nl80211 station, survey, wiphy and interface parsing; RSSI, rates, inactivity and channel utilization where the driver exposes them |
| Safe radio actions | Capability checks, channel/width/power validation, persisted rollback state, watchdog and hostapd CSA completion handling |
| Coordination | Interference-aware channel planning, backhaul protection, weak/missing/stale backhaul heal directives |
| GPS | Optional fix reporting and controller-side inter-node distance |
| Deployment safety | Additive installer, runtime vdevs, no `/etc/config/wireless` edits, no `wifi` reload, disabled-by-default service |
| Build and licensing | MIT project source, no cgo, no Go module dependencies, static Linux/AArch64 cross-build |

## Device validation and unavailable capabilities

- The new pure-Go netlink and UNIX-control-socket adapters compile for
  Linux/AArch64 and have bounded parser/message tests. Earlier cgo adapters
  formed a two-node RF link; repeat that test with the new binary before fleet
  deployment.
- The 802.11s/HWMP path is implemented against standard Linux and
  wpa_supplicant interfaces, but both supplied T2s report only `managed`, `AP`,
  `AP/VLAN`, and `monitor` modes. They do not advertise `mesh point`, so this
  path cannot currently be activated on those devices. Use the installed QCA
  EasyMesh stack for T2 backhaul until supported firmware exposes another
  validated forwarding path.
- A radio is identified on the wire by its kernel phy number in one byte. A
  router's radios are numbered from zero and never get near that, but a host
  that creates and destroys radios repeatedly (the simulated-radio lab does)
  must reboot before the number passes 255; `tools/vlab/vlab.py` does so.
- Channel and transmit-power transactions are extensively mock-tested. Enable
  real actuation only after device readback, watchdog rollback, and management
  reachability are verified on both firmware variants.
- The simulator covers loss, duplication, replay, partition merge, simultaneous
  reboot and 128 agents. It does not establish physical airtime capacity.
- `tools/mesh3-validate.py` runs 21 pass/fail cases against real daemons on a
  three-node container mesh (formation, failure, restart, partition, loss,
  delay, impostors, replay, two-hop relay). It has no radios, so it validates
  the control plane, not Wi-Fi link recovery.

## Remaining premium-equivalent work

1. **T2 integration:** map and validate the installed QCA EasyMesh/IEEE 1905
   APIs, then integrate WantasticMesh as an observe-first policy coordinator.
   Do not disable or replace the vendor stack until equivalent behavior and
   rollback are proven.
2. **Physical multi-hop proof:** validate a supported forwarding path as a
   four-node diamond and eleven-node/ten-hop chain, including bridged client
   traffic, path repair, throughput and latency under load.
3. **MLO control:** verify the T2 MLD/link ABI, model link-level failures and
   steering, and test simultaneous multi-link backhaul under load.
4. **Client steering and roaming:** add 802.11k/v measurements and BSS transition
   policy with hysteresis, client compatibility tracking, and rollback.
5. **Distributed recovery:** keep local forwarding recovery independent of the
   controller, specify split-brain authority, and validate partition-local
   operation on a four-node diamond.
6. **Automated root BSS lifecycle:** safely create and remove the additive root
   backhaul BSS without rewriting production wireless configuration.
7. **Physical scale evidence:** four-node diamond, eleven-node ten-hop path,
   then increasing node/load trials with p95/p99 latency, loss, recovery time,
   airtime, CPU and RSS measurements.
8. **Standards interoperability:** implement the mandatory EasyMesh/IEEE 1905
   Agent/Controller surface only if certification or mixed-vendor operation is
   a product requirement.

No item should be advertised as production-ready solely because it passes a
simulation. Hardware gates and rollback checks remain part of the feature.

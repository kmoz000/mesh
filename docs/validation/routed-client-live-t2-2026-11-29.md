# Disposable routed-client T2 trial, 2026-11-29

## Scope and guard

This tested a **synthetic routed client**, not a Wi-Fi station. The relay T2 (`10.255.255.39`) hosted a temporary Linux network namespace `wnz9x1` with `192.168.201.2/24` on a veth. Its peer `wrz9x1` held `192.168.201.1/24`; the client default route used that peer. Root (`10.255.255.38`) had one temporary route, `192.168.201.0/24 via 10.98.98.2 dev br-lan`. Two exact relay `FORWARD` accepts permitted only `192.168.201.2/32` ↔ `10.98.98.1/32` between the veth and `wmbhsta0`.

Before applying, independent router-local 180-second watchdogs were armed on both nodes. They read back boot ID and hashes of `/etc/config/network`, `/etc/config/dhcp`, `/usr/sbin/wmeshd`, management route, radio backhaul, and all trial objects. The script removes only its exact route, namespace, veth, and firewall rules on cleanup or watchdog expiry. It never writes UCI, DHCP pools, bridge, Wi-Fi configuration, or the installed daemon. Use `tools/t2-routed-client-live-trial.sh` only with this exact T2 topology; the hard-coded trial addresses are deliberately not a general configuration planner. The capability-driven planner remains `internal/routedclient`.

Preflight readback: root DHCP pool `.3–.126`, relay `.127–.251`; both boot IDs matched post-trial; root and relay had no `192.168.201.0/24` route; relay forwarding was `1`, veth module loaded, and `wmbhsta0` associated to `02:03:7f:12:dd:df`. The backhaul route was root `10.98.98.1 → 10.98.98.2 dev br-lan`, relay reverse `dev wmbhsta0`. Management routes remained on `wantastic0`.

## Result

| Source-bound direction | Sent / received | Loss | Timing valid |
| --- | ---: | ---: | --- |
| Relay namespace `192.168.201.2` → root `10.98.98.1`, bound to `wcz9x1` | 100 / 100 | 0% | yes, 0 scheduler misses |
| Root `10.98.98.1` → relay namespace `192.168.201.2`, bound to `br-lan` | 100 / 100 | 0% | yes, 0 scheduler misses |

Both probes ran concurrently at 100 ms intervals for 10 seconds. During the trial the relay's two scoped `FORWARD` rules each counted 200 packets / 8,800 bytes, and `ip route get 192.168.201.2 from 10.98.98.1` selected `via 10.98.98.2 dev br-lan`. These counters and routes establish that this was a forwarding/return-path test rather than a local-only response. Raw traces: [outbound](evidence/routed-client-live-t2-2026-11-29/out.json) and [return](evidence/routed-client-live-t2-2026-11-29/back.json).

After cleanup, both `192.168.201.0/24` route lookups were empty, `wnz9x1` and `wrz9x1` were absent, and both exact firewall-rule checks returned absent. The root and relay watchdog active markers were absent. The relay event log included `apply_drift`, `watchdog_cleanup`, and two `cleaned` lines while the explicit cleanup overlapped a watcher read; this was a cleanup race in event reporting. The tool now marks explicit cleanup in progress so the watcher does not label partial removal as drift. The observed trial result predates that event-reporting refinement. It does not affect the verified final resource removal.

Post-cleanup backhaul probes were 30/30 in both directions at 100 ms with valid timing: [root](evidence/routed-client-live-t2-2026-11-29/radio-root-post.json), [relay](evidence/routed-client-live-t2-2026-11-29/radio-relay-post.json). The root and relay boot IDs, config hashes, and installed daemon hashes equaled the watchdog snapshots. Root DHCP stayed `.3–.126`; relay stayed `.127–.251`; relay `wpa_state=COMPLETED` at the same BSSID.

## Exact cleanup and limits

On each router, `/bin/sh /tmp/t2-routed-client-live-trial.sh cleanup root z9x1` or `cleanup relay z9x1` removes the matching objects; `status` must say `phase=cleaned`. The guard also runs cleanup independently at 180 seconds or on invariant failure. The trial used `/tmp` only and left no active route or forwarding state.

This proves a viable **L3 return path and scoped firewall policy** for a distinct relay client subnet on this two-node backhaul. It does not prove DHCP assignment to physical clients, station association, transparent L2 bridging, roaming/IP preservation, internet NAT, multi-hop behavior, throughput, or long-term stability. Production enablement still needs capability detection, ownership and duplicate-lease checks, topology-driven route advertisement/withdrawal, firewall policy integration, and a physical client/roaming campaign. The shared `192.168.200.0/24` mode remains rejected by the planner; the DHCP pool split alone does not resolve same-subnet return routing or mobility ownership.

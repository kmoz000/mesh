# Relay LAN netifd reconciliation: bounded failed maintenance trial

On 29 November 2026 UTC, the relay's UCI and kernel LAN address were
`192.168.200.2/24`, but `ubus call network.interface.lan status` still
reported the pre-migration `.1`. This meant the earlier unique-LAN trial had
not reconciled netifd's operating state. The live read-only inventory also
found `ath3` attached to `br-lan`, a routed three-address `wmbhsta0`, no
associated `ath3` station, and no carrier on the relay's wired client port.

## Guarded trial and failure

The [exact attempted guard](evidence/netifd-reconcile-nov29g/attempted-guard.sh)
has SHA-256
`02e70d31e84a9e0affd8db4dc58bd207466c564967f6242a66f9a91282fcc006`.
It captured boot, network/DHCP hashes, addresses, routes and pre-trial netifd
state; armed a detached 90-second router-local watcher; then invoked
`ifdown lan; ifup lan` on the relay only. It did not change UCI, the installed
daemon, root router, or the dedicated management interfaces.

**This maintenance method failed its safety gate.** QSDK's `ifup lan`
restarted Wi-Fi VIFs, temporarily removed `ath3` and `br-lan`, and recreated
the backhaul STA with a new ifindex (116 → 121). The command's terminal output
included driver `-22` errors, missing-interface messages and wireless
reconfiguration; the full terminal transcript was not retained as a raw file.
The watcher's strict interface-identity check logged `invariant_failed`, then
its automatic rollback exited while `br-lan` was transiently absent. The
first `start` command also returned an error because BusyBox `sleep` rejected
`0.1`; inspection immediately after that error confirmed the detached watcher
had started. The explicit `rollback` command ran after the interface returned,
preserved the pre-trial runtime `.2`, and cleared the active marker. The
[guard evidence archive](../../raw/netifd-reconcile-nov29g/relay-guard-evidence.tgz)
contains the pre-state, `invariant_failed` and
`rollback_runtime_address=192.168.200.2/24` events. The attempted script is
retained for audit only and was removed from the router. **Do not reuse it for
a production LAN change.**

The trial did reconcile netifd: post-trial UCI, kernel address and ubus all
reported `.2`. The final [readback](../../raw/netifd-reconcile-nov29g/final-readback.txt)
shows the original boot ID, network/DHCP hashes, daemon SHA-256
`921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647`,
exact root BSSID `02:03:7f:12:dd:df` at 6595 MHz, radio route via
`wmbhsta0`, and management route via `wantastic0`. The active marker and old
LAN rollback hook were absent. Temporary probe binaries and the attempted
guard script were removed; the per-trial state directory remains for audit.

## Bounded post-trial forwarding check

Both routers retained their boot IDs and installed daemon hashes. Source-bound
radio probes at 100 ms for 30 seconds returned 300/300 replies in each
direction, with zero scheduler misses and valid timing:

| Direction | Median RTT | p95 RTT | Maximum RTT | Raw trace |
| --- | ---: | ---: | ---: | --- |
| Root → relay | 1.821 ms | 3.317 ms | 5.012 ms | [JSON](../../raw/netifd-reconcile-nov29g/root-probe.json) |
| Relay → root | 1.841 ms | 2.900 ms | 5.026 ms | [JSON](../../raw/netifd-reconcile-nov29g/relay-probe.json) |

Those probes establish recovery after the restart, not uninterrupted client
service during it. No `ath3` physical client or wired cable was available, so
this trial does not qualify client forwarding or wired failover. Future LAN
configuration changes need a path that does not cause QSDK to cycle all Wi-Fi
VIFs, plus a guard that tolerates transient interface disappearance and can
always clear its marker. All retained files are listed in the [SHA-256
manifest](t2-relay-netifd-reconcile-2026-11-29.sha256).

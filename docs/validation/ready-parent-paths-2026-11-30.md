# Automatic parent selection on the current forwarding tree

The controller in `37a0896` considers the exact parent BSSID the station can join now. For an ordinary move between working paths, it compares the number of verified hops actually forwarding on each path. An unarmed scan candidate can no longer hide an available improvement. A candidate parent's own proposed shortcut does not count until that parent switches. Degraded exploration still requires a measured service improvement before committing a longer path. A fresh report also accounts for the age of the link observations it contains.

Four independent OpenWrt ARM64 radio simulations exercised the production daemon, protected associations, a source-bound ping stream, controller reconciliation, agent action journals and independent AP authorization. The stream's longest gap measures time between received replies, including probe pacing and guest scheduling.

| Trial | Final forwarding path | Replies / sent | Longest gap |
|---|---|---:|---:|
| [Direct shortcut](evidence/ready-parent-paths-2026-11-30/shorter.json) | Shortened from two hops to one | 76 / 81 | 378.0 ms |
| [Candidate dropped IP traffic](evidence/ready-parent-paths-2026-11-30/rollback-1.json) | Restored original relay | 112 / 139 | 1753.6 ms |
| [Independent drop trial](evidence/ready-parent-paths-2026-11-30/rollback-2.json) | Restored original relay | 108 / 136 | 1791.8 ms |
| [Degraded direct path](evidence/ready-parent-paths-2026-11-30/degraded.json) | Moved from a weak direct link to a measured two-hop path | 99 / 106 | 483.2 ms |

The drop rules counted 20 and 21 dropped echo requests in the two rollback trials respectively. In the degraded scenario, signal began at −85 dBm and the relay path improved upload, download and connection time before the controller committed the move. Those rates reflect a simulated radio and traffic shaping. [First drop](evidence/ready-parent-paths-2026-11-30/rollback-1.log) · [Second drop](evidence/ready-parent-paths-2026-11-30/rollback-2.log) · [Degraded path](evidence/ready-parent-paths-2026-11-30/degraded.log)

In development, a candidate could age out between station readiness and directive execution. The first instrumented three-start series yielded one applied shortcut, one rejected directive and one verified rollback. The rejected attempt reached no association mutation or injected packet loss. The change permits a bounded passive refresh on the instructed compatible frequency and requires fresh matching security evidence before joining. An initial run on the corrected build verified a shortcut, then the local simulation guest stopped responding during the next trial as host storage filled. The incomplete trial has no result. The four trials above ran in a separate disposable guest on the final build. [Rejection trace](evidence/ready-parent-paths-2026-11-30/before-expired-readback.log)

Reproduce the three cases with `python3 tools/vlab/vlab.py parent-switch --json shorter.json`, `python3 tools/vlab/vlab.py parent-rollback --json rollback.json` and `python3 tools/vlab/vlab.py parent-degraded-relay --json degraded.json`. The controller regression `TestChooseReadyShorterPathOnAppliedTree` additionally covers a four-node tree with two scanned targets, only one locally ready, and rejects equal and longer healthy paths. Physical alternate-parent handoff still requires three independent node roles.

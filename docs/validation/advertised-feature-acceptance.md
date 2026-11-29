# Advertised feature acceptance and evidence

The public landing page at `wmesh.wantastic.app` describes the T2 v0.1.0
single-link backhaul as measured and labels AI prediction, MLO, roaming and
wired failover experimental. A later release may remove an experimental label
only when the corresponding gate below passes on a fixed source digest. Each
result must include hardware/firmware, actual radio capabilities and channel,
topology, traffic endpoints, raw samples, failures and rollback outcome.

| Feature | Current evidence | Release gate |
| --- | --- | --- |
| Single-link backhaul and link quality | Two T2s at 160 MHz; eight-stream router-to-router receiver goodput 1.406 and 1.613 Gbit/s; guarded upgrades passed 900/900 probes in each direction. | Repeat sustained bidirectional goodput, loss and loaded latency on the shipped binary. Show both nodes' association, width, security, link counters and independent management continuity. |
| Nearby client throughput | No 2×2 client-to-wired-server result. The 2.0–3.8 Gbit/s 320 MHz same-room figure is a qualification target for capable hardware, not a control threshold. | Follow [client throughput protocol](wi-fi-7-client-throughput-target.md); report direct and relay paths separately and retain every run. A Wi-Fi 6 or narrower-channel deployment is judged against its measured baseline and capability, not the 320 MHz target. |
| Adaptive parent and self-healing | Proposal planner, applied-tree transaction scheduler and fault simulation exist; no automatic live parent actuation. Earlier single-link deauthentication pilot reported 0.4 s link return and 1.6 s traffic return. | On a topology with an alternate parent, ten trials per fault with external 100 ms probes and traffic; no loops or duplicate address/route ownership; traffic resumes within 10 s and local rollback works without controller contact. |
| Client roaming | Animated page simulation is synthetic; no field client-roaming distribution. | Use real clients of different capabilities and security modes. Record association and end-to-end traffic interruption for at least ten roams per condition, plus p50/p95/max and loaded latency. A node parent change and a client roam are separate events. |
| Multi-radio and MLO | Earlier experimental pilot reached 2.872 Gbit/s with two 6 GHz links; single-link survivor failed. The current v3 candidate cache covers the managed single-link STA only. | Qualify one-link survivor, link return and two-link capacity on actual MLO-capable devices. Single-radio devices must remain supported without MLO fields. Report each link's goodput, retries and airtime, as well as aggregate traffic. |
| Wired-to-mesh failover | Earlier pilot failed client traffic forwarding after wired loss. | Ten wired removal/restore trials with external client traffic, unique selected uplink and no bridge loop; meet the 5 s transition targets in [T2 gates](t2-qualification-gates.md). |
| On-device AI | Compact model and synthetic-game results exist; T2 driver lacks required duration features, so model is disabled there. | Collect labelled histories across devices, sites and faults; freeze device/time holdout; show false alarms per router-day, outage recall, lead time and calibration, and prove deterministic fallback when features are absent. |
| Install and rollback | v0.1.0 two-node remote profile has guarded rollout evidence. | Install and rollback on each supported firmware/device profile with binary hashes, independent management and traffic checks. Publish only profiles that passed; detect unsupported capabilities instead of assuming Wi-Fi 7, 320 MHz, two radios or MLO. |

The protocol's decisions must use fresh capability and operating-state reports:
radio count, bands, current and supported widths when exposed, AP ownership,
actual association, MLO link membership, security, candidate age and loaded
link measurements. Missing evidence means an unavailable optimization, not a
reason to infer capability. Throughput, latency and recovery are measured
separately so one favorable metric cannot conceal another regression.

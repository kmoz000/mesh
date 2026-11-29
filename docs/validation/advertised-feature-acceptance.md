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
| Nearby client throughput | No 2×2 client-to-wired-server result. A [repeatable real-client runner](../../tools/client-throughput/README.md) now records all runs and concurrent latency. The 2.0–3.8 Gbit/s 320 MHz same-room figure is a capability-specific target, not a control threshold. | Follow [client throughput protocol](wi-fi-7-client-throughput-target.md); report direct and relay paths separately. A Wi-Fi 6 or narrower-channel deployment is judged against its measured baseline and capability. |
| Adaptive parent and self-healing | A capability-driven controller actor, authenticated one-command state, explicit opt-in agent trial runner and detached router-local rollback guard exist. The controller has a default-off experimental runtime hook requiring root-owned station identity proof; it has not been enabled on T2. The guard's daemon-crash behavior passed a separate-process Linux test, not a T2 trial. Earlier single-link deauthentication pilot reported 0.4 s link return and 1.6 s traffic return. | Qualify managed STA ownership and end-to-end command/rollback on an alternate-parent topology, then ten fault trials with external 100 ms probes and traffic; no loops or duplicate ownership; traffic resumes within 10 s. |
| Client roaming | Animated page simulation is synthetic. A [real-client association and traffic analyzer](../../tools/client-roam/README.md) exists; no field roaming distribution. | Use real clients of different capabilities and security modes. Record association and end-to-end traffic interruption for at least ten roams per condition, plus p50/p95/max and loaded latency. A node parent change and a client roam are separate events. |
| Multi-radio and MLO | Earlier experimental pilot reached 2.872 Gbit/s with two 6 GHz links; single-link survivor failed. A guarded QSDK AP BSS adapter, exact owner-receipt verifier and fallback probe exist, but no controlled VIF provisioner or runtime trial command has passed hardware; the v3 candidate cache covers the managed single-link STA only. | Form and verify a two-link forwarding baseline, then qualify one-link survivor, link return and two-link capacity. Single-radio devices remain supported without MLO fields. Report each link and aggregate traffic. |
| Wired-to-mesh failover | Earlier pilot failed client forwarding. The mandatory duplicate-LAN-address preflight fails closed; [live inventory](t2-wired-failover-next-trial-2026-11-29.md) found the root/relay address conflict and no carrier on the wired test ports. | Give the relay a unique LAN address, connect the test cable and client, then run ten wired removal/restore trials with external client traffic, unique selected uplink and no bridge loop; meet the 5 s targets in [T2 gates](t2-qualification-gates.md). |
| On-device AI | Compact model remains disabled on T2. A [30-second live relay capture](t2-field-ai-capture-2026-11-29.md) had 15 valid samples and zero complete v1 model inputs because TX/RX duration was missing; one-hour read-only captures on both devices are in progress. | Collect labelled histories across devices, sites and faults; freeze device/time holdout; show false alarms per router-day, outage recall, lead time and calibration, and prove deterministic fallback under missing features. |
| Install and rollback | v0.1.0 two-node remote profile has guarded rollout evidence. | Install and rollback on each supported firmware/device profile with binary hashes, independent management and traffic checks. Publish only profiles that passed; detect unsupported capabilities instead of assuming Wi-Fi 7, 320 MHz, two radios or MLO. |

The protocol's decisions must use fresh capability and operating-state reports:
radio count, bands, current and supported widths when exposed, AP ownership,
actual association, MLO link membership, security, candidate age and loaded
link measurements. Missing evidence means an unavailable optimization, not a
reason to infer capability. Throughput, latency and recovery are measured
separately so one favorable metric cannot conceal another regression.

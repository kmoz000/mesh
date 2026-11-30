# Advertised feature acceptance and evidence

The public landing page at `aiwifimesh.wantastic.app` describes the T2 v0.1.0
single-link backhaul as measured and labels AI prediction, MLO, roaming and
wired failover experimental. The regular agent recovered a dedicated routed service during both a running outage and a cold-start outage in an [OpenWrt multi-link simulation](evidence/agent-service-route-2026-11-30/README.md). A later release may remove an experimental label
only when the corresponding gate below passes on a fixed source digest. Each
result must include hardware/firmware, actual radio capabilities and channel,
topology, traffic endpoints, raw samples, failures and rollback outcome.

The current T2 backhaul sustained 2.077 Gbit/s from root to relay and 2.098 Gbit/s from relay to root in separate 30-second repeats. Each of these four runs met the 10 ms loaded p95 target. They used sender pacing on the two routers. [Sustained calibration](evidence/t2-root-parent-handover/sustained-directional-calibration/README.md)

A [four-slot reverse TCP application test](evidence/t2-reverse-application-service/README.md) delivered 2.096 Gbit/s twice with all 320 requests completing within 80 ms, versus 55/320 in the stock controls. Loaded application p95 was 17.81 and 20.22 ms, with 844 and 362 bulk TCP retransmissions. A subsequent [bounded rate search](evidence/t2-reverse-application-service/search/README.md) qualified 1.073 Gbit/s twice with application p95 of 9.58 and 9.28 ms and zero retransmissions. The 2 Gbit/s and 10 ms application target remains open.

In a four-slot comparison with both T2s sending simultaneously, two 128 KiB write runs delivered at least 1.19696 Gbit/s each way, around 2.394 Gbit/s combined. Loaded p95 RTT was 9.070 and 8.757 ms with zero TCP retransmissions and all 320 probes returned. At the same sender offer the two 32 KiB runs exceeded 10 ms p95. [Simultaneous application write comparison](evidence/t2-balanced-write-size/README.md)

The root's candidate `cameshd` proposed a 1.20 Gbit/s offer in each direction during a fresh session on the 160 MHz T2 backhaul. The first transfer reached 10.91 ms p95. The deterministic calibrator reduced the offer, required two passing measurements and then explored higher offers. Its fastest repeated slower-direction goodput in this session was **1.135 Gbit/s simultaneously each way** at a sender offer of 1.13750 Gbit/s each way. Loaded p95 at that setting was 9.82 and 7.70 ms. [Receiver and calibration results](evidence/t2-balanced-boundary/README.md)

In a fresh measurement session the T2 pair delivered at least 1.13549 Gbit/s in each direction simultaneously, with 6.050 and 6.717 ms p95. Both 18-second repeats had zero TCP retransmissions and all 320 probes returned. That sender offer had exceeded 10 ms in the earlier session. [Independent repeat campaign](evidence/t2-balanced-goodput/refinement/README.md)

In the first session with simultaneous traffic the T2 pair sustained at least 1.0227 Gbit/s per direction in two 18-second repeats, with loaded p95 of 6.616 and 6.843 ms. Stock controls delivered 0.227 and 0.267 Gbit/s on the slower leg. [Simultaneous receiver, CPU and latency measurements](evidence/t2-balanced-goodput/README.md)

The dedicated TCP service returned to Ethernet within 4.466 seconds in both directions on all seven attempted physical carrier faults. Six connections delivered every record. Trial 7 reset after record 96. Two trials showed payload in both directions strictly during carrier zero, and one passed all criteria. The remaining three prespecified trials were unrun after the reset. [Seven-trial hardware evidence](evidence/t2-carrier-ten-physical/README.md) · [Initial timed return](evidence/t2-marked-return-hold-physical-2026-11-30/README.md)

Three new diagnostic faults on the same candidate completed the original socket in both directions and resumed payload on Ethernet within five seconds in every trial. One passed the strict two-way Wi-Fi payload overlap gate. Five capture points recorded zero resets on the observed tuples. The previous reset remains unresolved. [Diagnostic results and packet captures](evidence/t2-wired-return-reset-diagnostics/README.md)

In four physical faults comparing polling with a kernel-event listener plus polling, each original TCP socket delivered 420 records per direction and wired payload returned within 4.476 seconds. Both polling runs and one of two listener runs delivered payload both ways while carrier was down. Verified Wi-Fi service took 157–455 ms across polling runs and 263–608 ms with the listener. These timings showed no repeatable listener advantage. [Matched carrier-fault results](evidence/t2-carrier-wake-abba/README.md)

On the existing 6 GHz backhaul the frozen congestion model warned before all three controlled load ramps, 8.7–9.8 seconds in advance, with zero warnings in 41 eligible quiet windows. [Prospective 6 GHz transfer](evidence/t2-native-demand-6ghz-transfer/README.md)

A subsequent preregistered 6 GHz holdout deliberately separated moderate bursts, gradual overload and abrupt overload. The on-device model warned before both gradual onsets and neither abrupt onset. It warned in 14 of 83 quiet windows. Eleven of those warnings occurred in the two moderate-only blocks. All 2,950 independent echo transactions succeeded. [Mixed-load scores and receipts](evidence/t2-native-mixed-demand/README.md)

A new prospective capture tested gradual, abrupt and moderate-only workloads in both directions. The direction-invariant challenger and V2 each predicted both gradual slowdowns and missed both abrupt ones. Quiet-window warnings fell from 14/83 to 10/83. The challenger missed all nine eligible events in three separate historical 5 GHz sessions, where V2 detected six. It remains a research model. [Matched physical results](evidence/t2-directional-demand-holdout/README.md)

On 5 GHz the frozen congestion model warned before 6 of 9 eligible slowdowns across three held-out controlled sessions on one pair. The rate rule warned before 4. Only the last session was prospective for the model. [Paired prediction results](evidence/t2-native-demand-paired/README.md)

| Feature | Current evidence | Release gate |
| --- | --- | --- |
| Single-link backhaul and link quality | With a [temporary change to receive-queue CPU affinity on both T2s](t2-backhaul6-bilateral-rps-root-2026-11-30.md), the installed 160 MHz backhaul delivered 2.445 Gbit/s AP to relay and 2.458 Gbit/s relay to AP across the full eight-stream test windows. Loaded p95 RTT rose to 22.0 and 28.6 ms. Two T2s at 160 MHz. A [one-hour idle-path field run](t2-field-hour-2026-11-29.md) returned 36,000/36,000 probes in each direction, with 3.171/3.162 ms p95 RTT relay/root sourced. The installed candidate's [loaded comparison](t2-22c49f1-loaded-comparison-2026-11-29.md) measured 1.446/1.402 Gbit/s separate-direction router-to-router TCP and 1,800/1,800 concurrent probes in each direction; simultaneous bidirectional rates remained asymmetric. Its [ten-trial AP deauthentication campaign](t2-candidate-22c49f1-deauth-2026-11-29.md) measured p50/p95/max three-reply forwarding recovery of 1.133/2.056/2.760 s, with valid 100 ms timing in every trial. The [old-versus-candidate comparison](t2-deauth-old-vs-22c49f1-2026-11-29.md) preserves two longer candidate reassociations without attributing cause. | Repeat longer, randomized sustained bidirectional goodput, loss and loaded latency on the shipped binary. Show both nodes' association, width, security, link counters and independent management continuity. |
| Nearby client throughput | The [paced T2 client comparison](evidence/t2-client6-parked-station-2026-11-30/paced/README.md) passed the joint 2 Gbit/s and 10 ms target. With 160 MHz, temporary receive steering and eight streams paced at 265 Mbit/s each, the dedicated T2 station delivered 2.107 Gbit/s up and 2.112 Gbit/s down at loaded p95 RTT of 7.983 and 8.216 ms. All 162 probes returned. The unpaced controls exceeded 17 ms p95 in both directions. A dedicated 4×4 T2 station formed a fresh WPA3 association at 6595 MHz/160 MHz with its mesh daemon stopped. Bilateral receive steering delivered **2.232 Gbit/s upload and 2.468 Gbit/s download** in separate eight-stream TCP runs. Loaded p95 RTT reached **16.61/19.86 ms**, exceeding the trial’s 10 ms budget. The unchanged and restored queue settings delivered 1.243/1.769 and 1.272/1.689 Gbit/s respectively. This result covers the dedicated T2 client role on its permanent radio MAC. [Client A/B/A and raw receiver records](evidence/t2-client6-parked-station-2026-11-30/README.md). A [four-process, eight-stream hardware run](t2-fronthaul5-parallel-root-2026-11-30.md) measured 1.572 Gbit/s upload and 1.411 Gbit/s download across the full test intervals on the 5 GHz EHT80 T2 client path. A real T2 WPA3 station on 5 GHz/80 MHz reached **1.445 Gbit/s upload and 1.263 Gbit/s download** to a server attached to the peer AP. Stock and restored limits gave about 30 Mbit/s in both directions. Loaded p95 RTT was 16.96 ms up and 9.28 ms down. [All 12 receiver measurements](t2-fronthaul5-real-station-2026-11-30.md). A separate two-hop run crossed the 5 GHz fronthaul and 6 GHz/160 MHz backhaul at 1.035 Gbit/s upload and 1.002 Gbit/s download with four TCP streams. Loaded p95 RTT was 9.11/9.49 ms. The client and server used separate network stacks on the root chassis, and packet captures verified both wireless hops. [Native routed test](t2-fronthaul5-routed6-2026-11-30.md). On a separate 5 GHz/80 MHz link, a 4×4 T2 station delivered 1.355 Gbit/s to the root and received 1.417 Gbit/s after raising the native TDMA speed limit on both radios. The baseline and restored setting both measured about 30 Mbit/s. These are router-local endpoints. [Controlled A–B–A and receiver evidence](t2-5ghz-secure-throughput-2026-11-29.md). A [T2 acting as an isolated WPA3 client](t2-isolated-24ghz-client-2026-11-29.md) delivered 30.139 Mbit/s to the root and 29.880 Mbit/s back over 2.4 GHz at 20 MHz. A [separate client MAC behind the integrated T2 relay](t2-native-wds-capacity-root-2026-11-29.md) delivered 1.269 Gbit/s upstream and 1.337 Gbit/s downstream over native four-address 5 GHz/80 MHz Wi-Fi. The namespace client used four TCP streams for six seconds per direction, with both radios configured before the new AP and station were brought up. At the higher rate all 140 concurrent TCP connection attempts completed, with p95 connection time of 13.55 ms. The 2×2 client-to-wired-server gate remains open. A [read-only live inventory](t2-client-gate-audit-2026-11-29.md) found no associated T2 client or wired server; the workspace host has Wi-Fi 6 at 80 MHz and reaches the routers over an overlay. A [repeatable real-client runner](../../tools/client-throughput/README.md) records all runs and concurrent latency. The 2.0–3.8 Gbit/s 320 MHz same-room figure is a capability-specific target, not a control threshold. | Follow [client throughput protocol](wi-fi-7-client-throughput-target.md); report direct and relay paths separately. A Wi-Fi 6 or narrower-channel deployment is judged against its measured baseline and capability. |
| Adaptive parent and self-healing | The [physical RC1 controller and relay](evidence/t2-parent-admission-rc1-2026-11-30/README.md) exchanged 49 authenticated report/ACK pairs. All 197 source-bound probes across both observation windows returned. The original parent stayed selected. A [three-node OpenWrt trial](evidence/openwrt-parent-partial-revocation/result.json) switched an enrolled leaf to the root despite a retired sibling mapping, with a maximum reply gap of 438.9 ms. With a faulty candidate 20 dB stronger than the working AP, the corrected wildcard-profile rollback restored the original BSSID in 6.56 seconds and delivered 5/5 source-bound probes in OpenWrt simulation. The earlier binary stayed on the failed AP and delivered 0/5. [Matched stronger-candidate receipts](parent-unpinned-admission-2026-11-30.md). A [three-node OpenWrt round trip](openwrt-parent-readback-2026-11-30.md) automatically selected a relay and then returned to the root after path conditions reversed. An 18-second AP readback interruption preceded the first confirmation. Maximum probe gaps were 445.2 and 413.2 ms. A capability-driven controller actor, authenticated one-command state, exact source/target trial-readiness proof, explicit opt-in agent trial runner and detached router-local rollback guard exist. The [direct T2 parent route verifier](t2-direct-parent-route-2026-11-29.md) passed read-only on relay. Challenged remote-parent proof and measured improvement are wired behind separate experimental flags; the [source-bound sampler](../design/parent-service-sampler.md) and degraded-link explore/rollback policy pass software tests but remain disabled on T2. The OpenWrt service exposes discovered-target trials. A two-port Linux bridge lab passed source-bound transfers on the observed forwarding port and rejected attribution to the other port. The sampler checks the staged candidate profile before promotion. A [three-node OpenWrt radio simulation](openwrt-parent-campaign-2026-11-29.md) passed 9/10 direct-parent switches and 3/3 forwarding-fault rollbacks. A [service-measurement campaign](openwrt-measured-parent-2026-11-29.md) accepted a faster parent in 10/10 simulated starts and restored the original parent in 10/10 slower-path trials. A degraded direct path also moved to a faster two-hop relay in five consecutive simulated starts. A physical alternate-parent transfer remains open. The [candidate ten-trial AP-side fault campaign](t2-candidate-22c49f1-deauth-2026-11-29.md) passed single-link recovery on the current parent, not alternate-parent selection. | Prove both parent APs and per-port forwarding where bridged; qualify managed STA ownership, measured improvement and end-to-end command/rollback on an alternate-parent topology, then ten fault trials with external 100 ms probes and traffic; no loops or duplicate ownership; traffic resumes within 10 s. |
| Client roaming | The [two paired protected handoffs on QSDK](evidence/t2-managed-roam-90edad12-2026-11-30/README.md) measured whether letting an explicitly selected target continue associating for 400 ms would preserve WPA3 service. Neither direction received a target EAPOL M1 before forced recovery. Client-side TCP gaps increased from 1.20/1.30 s to 2.10/2.00 s across the two trials. The waiting change was reverted in 8b165721. The [ten-handoff T2 campaign](t2-managed-protected-roam10-root-2026-11-30.md) completed all ten protected BSSID changes on one physical AP radio. The [managed station](t2-protected-roam-ten-relay-2026-11-30.md) measured successful TCP-connect gaps of 1.200–1.801 s (median 1.250 s). The [two-BSSID T2 experiment](t2-isolated-bssid-handoff-2026-11-29.md) measured 0.92–0.95 s traffic gaps with controlled SAE reconnect and 4.66–4.67 s using ordinary reassociation. Both BSSIDs shared one AP radio. The FT-over-DS request was rejected under required PMF. A [protected AP-initiated BTM attempt on T2](t2-protected-btm-root-2026-11-29.md) reached target reassociation but timed out in the four-way handshake. A [three-radio OpenWrt kernel simulation](openwrt-client-roaming-2026-11-29.md) measured ten authorized BSSID changes with post-move service recovery and a maximum observed reply gap of 3.316 s. Client-measured selection held an equal-strength source and invited a handoff after a measured 20 dB gain. On a managed T2 station, the [integrated WPA3 recovery](t2-managed-btm-root-2026-11-30.md) completed reciprocal protected handoffs between BSSIDs on one AP radio. Root recorded 1.370 s and 1.510 s TCP reply gaps. The client later disconnected and rejoined the other BSSID without an invitation. A [protected managed-client trial](t2-managed-roam-alpha5-relay-2026-11-30.md) completed three handoffs on one physical AP with TCP gaps of 1.20, 1.70 and 1.80 s. The animated page simulation is synthetic. A [real-client association and traffic analyzer](../../tools/client-roam/README.md) exists; the [live inventory](t2-client-gate-audit-2026-11-29.md) found no associated T2 client, so there is no field roaming distribution. | Use real clients of different capabilities and security modes. Record association and end-to-end traffic interruption for at least ten roams per condition, plus p50/p95/max and loaded latency. A node parent change and a client roam are separate events. |
| Multi-radio and MLO | A [matched four-run OpenWrt comparison](evidence/hwsim-service-cadence-2026-11-30/README.md) measured longest service reply gaps of 2.244 and 2.297 s with the published RC3 and 1.741 and 1.703 s with the revised TCP probe cadence. The service used a separate standby radio. In the [two-link OpenWrt radio simulation](hwsim-service-host-fallback-2026-11-30.md), RC3 moved a service to standby after abrupt AP member loss, restored the AP station entry with a directed reconnect, and returned the service to the MLD. The longest reply gap was 2.301 s at failover. All 286 probes between fallback and return and all 927 post-return probes succeeded. The management default stayed in place. The [T2 kernel routing test](evidence/t2-service-host-route-netns-2026-11-30/README.md) moved the service route in both directions and returned 14/14 probes in isolated namespaces. A [same-radio secured fallback](openwrt-mlo-same-phy-fallback-2026-11-30.md) restored a dedicated routed service following abrupt MLO member loss in OpenWrt hwsim. The final run recorded a 2.350 s reply gap. An earlier T2 pilot reached 2.872 Gbit/s with two 6 GHz links and failed single-link survival. [OpenWrt MLD trials](openwrt-mlo-survivor-2026-11-30.md) preserved 240/240 replies on an announced secondary-link removal. Abrupt secondary-link disable interrupted traffic on both simulated AP builds. A guarded QSDK AP BSS adapter, exact owner-receipt verifier and fallback probe exist, but no controlled VIF provisioner or runtime trial command has passed hardware; the v3 candidate cache covers the managed single-link STA only. The [current read-only T2 inventory](t2-mlo-gate-audit-2026-11-29.md) shows a working 160 MHz single-link path and no associated MLO link on the relay. | Form and verify a two-link forwarding baseline, then qualify one-link survivor, link return and two-link capacity. Single-radio devices remain supported without MLO fields. Report each link and aggregate traffic. |
| Wired-to-mesh failover | In a [physical T2 TCP-only fault](evidence/t2-wired-tcp-service-2026-11-30/README.md), carrier and ARP remained healthy as the agent moved a dedicated service route from Ethernet to Wi-Fi and back. A fresh HTTP connection returned the expected payload on all three legs. The relay verified wireless forwarding 608 ms after its third failed TCP probe. The production bridge manager passed a [Linux namespace test](wired-health-production-integration-2026-11-29.md) with carrier held up. The client received 160/160 pings, the longest reply gap was 2.145 s, and a gateway reply arriving on another bridge port was rejected. A [source-policy hardware trial](t2-source-policy-wired-radio-2026-11-29.md) returned 30/30 TCP connections across explicitly selected Ethernet, Wi-Fi and restored Ethernet paths. A [guarded automatic test-flow trial](t2-isolated-auto-failover-2026-11-29.md) recovered in 9.200 s with fresh host SSH sessions and 2.300 s with reused sessions. Three [router-local controller cycles](t2-router-local-policy-failover-2026-11-29.md) had maximum test-flow interruptions of 1.000 s root to relay and 1.101 s in reverse. Faults were confined to test traffic. Earlier pilot failed client forwarding. The [guarded relay LAN qualification](t2-relay-unique-lan-trial-2026-11-29.md) removed the duplicate address: root remains `.1`, relay now persistently uses `.2`. A later [guarded DHCPv4 split](t2-dhcp-pool-split-2026-11-29.md) assigned root `.3–.126` and relay `.127–.251`; disposable bridge-side clients received leases from the correct gateways and four 50/50 source-bound paths passed. This is local DHCP proof, not ath3 client forwarding. On the two live T2s, the [production manager](t2-production-wired-manager-2026-11-29.md) carried a test client over tagged Ethernet, GRETAP over 6 GHz, and restored Ethernet with a 1.610 s maximum interruption in the first client-bearing run. A [ten-cycle hardware campaign](t2-wired-root-campaign-2026-11-29.md) confirmed TCP on the radio during all ten wired faults and on Ethernet after all ten returns. Across 600 attempts, 470 succeeded and the longest failed-attempt to next-success interval was 1.680 s. A [native QSDK WDS trial](t2-native-four-address-root-2026-11-29.md) then forwarded a separate client MAC through a kernel-created `ath4.sta1` port and carried TCP in both directions at the configured 30 Mbit/s TDMA cap. A [native hardware failover campaign](t2-native-wired-root-2026-11-29.md) verified client TCP over WDS in all ten carrier-up Ethernet faults and over Ethernet after all ten restores. Of 1,200 new connections, 1,048 succeeded, with a longest streak of 17 timed-out attempts at 100 ms intervals. The [DHCP run](t2-native-four-address-dhcp-2026-11-29.md) then acquired a lease on Ethernet and renewed the same address from the same server over WDS and restored Ethernet. Each phase passed 20/20 source-bound client connections. With the [production AP supervisor and station command](t2-integrated-native-hardware-2026-11-29.md), shutting down the test VLAN also triggered native Wi-Fi failover. The client renewed its lease and passed 20/20 TCP connections on Wi-Fi and 20/20 after the wired return. The [physical Ethernet PHY campaign](t2-physical-carrier-ten-2026-11-30.md) confirmed native Wi-Fi client TCP during all ten real carrier losses and Ethernet TCP after all ten restores. Across 1,500 attempts, 1,378 connected and the largest gap between successful probe starts was 1.600 s. The [root captures](t2-physical-carrier-root-2026-11-30.md) bound wired forwarding recovery to 4.903 s in all ten cycles. The client had a distinct MAC behind the relay on an isolated bridge. The [published alpha.8, installed temporarily on both T2s](t2-production-air-client-root-2026-11-30.md), subsequently carried a real 2.4 GHz Wi-Fi client through all ten physical outages and restorations. A persistent connection and new TCP handshakes crossed native WDS during every loss and Ethernet after every return. The longest conservative upper bounds for a new TCP reply were 0.777 s on loss and 4.847 s on return. Existing-socket replies took at most 1.479 s and 4.997 s respectively. The client and server occupied separate namespaces on one T2 with an independently captured path through the other T2. Both stock LANs were restored. | The scoped two-T2 topology passed the five-second TCP loss/return targets in all ten physical trials. After correcting the [native test path MTU](t2-production-air-client-mtu-root-2026-11-30.md) to the observed 1,500 bytes throughout, the actual client delivered default-MSS TCP through both uplinks. Its upload/download rates were 29.49/29.83 Mbit/s on wired and 29.69/30.07 Mbit/s on WDS with a 30 Mbit/s fronthaul limit. Additional device and stock LAN profiles require their own qualification. [T2 gates](t2-qualification-gates.md). |
| On-device AI | In a [prospective 150-second T2 campaign](evidence/t2-native-demand-v2-prospective-2026-11-30/README.md), the frozen native V2 congestion advisory warned before 2/3 eligible episodes and in 2/27 quiet windows. V1 measured 2/3 and 5/27. The deterministic traffic-rate rule measured 1/3 and 1/27. This qualifies the reported traffic profile on this pair; natural outages and other sites remain open. In a [preregistered new physical session on the released RC](t2-native-demand-third-session-result-2026-11-30.md), the frozen native model and the deterministic traffic rule each warned before 2/3 congestion episodes. The model gave 6/29 quiet-window false warnings and the rule gave 2/29. On one episode the model warned 2 s earlier. All 69 on-device advisory decisions matched offline scoring. In a [controlled 5 GHz hardware holdout](t2-field-prequential-2026-11-30.md) both the frozen model and the continuously updated student warned before 0/2 abrupt AP-loss events and emitted zero warnings in 48 qualified healthy windows. The [frozen field audit](t2-frozen-field-gate-2026-11-29.md) counted 102 post-freeze endpoint windows on one T2 pair, zero natural positive incidents and 0/2 advance warnings before two separately induced traffic outages. The [trained integer V2 network ran live at both ends](v2-trained-synthetic-2026-11-29.md#live-scoring-at-both-ends-of-the-t2-backhaul). The two T2s returned 1,200/1,200 source-bound probes and produced zero failure proposals in 36 eligible windows. The [optional per-peer learner](t2-current-rule-shadow-2026-11-30.md) updates its weights in RAM from deterministic labels. Across 36 healthy field examples it made two pre-update errors, against 14 for the frozen model and zero for the always-healthy baseline. Radio decisions remain deterministic. A [216,000-row synthetic game and separate-seed evaluation](ai-game-2026-11-29.md) failed its predeclared gate: 3/50 outages recalled at 4.19 false alarms per simulated router-day. A [frozen deterministic refinement on a fresh seed](ai-game-refined-2026-11-29.md) also failed: 4/13 fading incidents at 10.42 false alarms per simulated router-day. The [one-hour relay capture](t2-field-hour-2026-11-29.md) had 1,800 valid rows, zero complete v1 model inputs because TX/RX duration was missing, and no positive traffic-outage labels; deterministic anomaly/degrading flags stayed clear in all 1,800 rows. The [V2 offline replay](../../tools/predict-v2-replay/README.md) reproduced 1,800/1,800 feature rows with no sequence, boot, counter-reset or timing gaps (source SHA-256 `34bca748608dfffdcb3541d963a1f7ccb8dee14eab0d46e90b1835c228cf8366`; feature SHA-256 `743b4edb333b34537d1bd35f671968cd5b4d0da81ea52390ec4581f2542c566d`). TX/RX durations and survey were absent in every row, and zero TX-failed remained unknown. V2 can now run schema-verified integer inference in an opt-in shadow trace without changing live decisions. A seeded synthetic replay checks scorer wiring, not field accuracy. | Collect labelled histories across devices, sites and faults; freeze a device/time holdout; train and calibrate V2; show false alarms per router-day, outage recall and lead time, and prove deterministic fallback under missing features before any model action. |
| Install and rollback | The [exact CI candidate 22c49f1](t2-22c49f1-guarded-rollout-2026-11-29.md) was installed relay-first and root-second on both T2s with timer and boot rollback guards, exact binary hashes and bidirectional 100 ms probes. Both guards were committed and disarmed after clean postinstall windows. The [independent management monitor](t2-candidate22-independent-management-2026-11-29.md) records three isolated overlay misses during root restart and separate `wantasticd` update outages. | Install and rollback on each supported firmware/device profile with binary hashes, independent management and traffic checks. Publish only profiles that passed; detect unsupported capabilities instead of assuming Wi-Fi 7, 320 MHz, two radios or MLO. |

On the root T2, the [durable controller deployment](evidence/t2-root-parent-handover/durable/README.md) installed the CI build from `ff749594` and enabled automatic parent selection. The supervised controller restarted, acknowledged 49 reports from the legacy relay, and retained the commissioned binding. Across the deployment, 125/125 Wi-Fi probes returned in each direction and 125/125 independent Ethernet management echoes returned. The new-boot path passed on [OpenWrt guests](https://github.com/kmoz000/mesh/blob/36f2f2e2/tools/t2-parent-controller-persist/openwrt-validation.txt). Both physical routers stayed on their existing boots. A three-node [OpenWrt RF simulation](evidence/openwrt-procd-capable-2026-11-30/commissioned-root.md) exercised an actual parent change. The two-radio-node hardware topology offers only one parent.

Both T2s also forwarded two distinct endpoint MACs over simultaneous protected 2.4 and 5 GHz four-address associations. Each peer passed both forward and return probes on its assigned WDS port. The independent 6 GHz witness returned all 70 probes. QSDK also allocated two extra AP interfaces on the active 5 GHz station PHY while both upstreams continued to forward. Those AP interfaces stayed down. A later [physical leaf trial](evidence/t2-protected-front-leaf/README.md) brought up both protected BSSs, but QSDK disconnected its existing 5 GHz upstream when a separate leaf joined at −26 dBm. The leaf never reached service and all 122 independent 6 GHz witness probes returned. With the QSDK independent-repeater mode leased for the next trial, the leaf joined A and completed 2/2 round trips through the protected two-hop path. Its front AP learned the correct source MAC. A [diagnostic repeat](evidence/t2-independent-front-a/repeat/README.md) recorded 2/2 leaf-initiated round trips, the expected root-side neighbor and forwarding entry, and only 1/2 root-initiated round trips. The coordinator held A, leaving physical handoff latency unmeasured. [Protected leaf service on A](evidence/t2-independent-front-a/README.md). Automatic parent switching stays disabled by default. [Radio admission receipts](evidence/t2-front-pair-admission/README.md) [Simultaneous forwarding and restore evidence](evidence/t2-split-wds-upstreams/README.md)

The new `cameshd` [guarded rollout plan](t2-cameshd-guarded-rollout-plan-2026-11-29.md)
and [procd fence lab](cameshd-procd-fence-2026-11-29.md) remain review-only.
The staged helper cancels direct restart descendants and checks the old
daemon's exact procd command/PID/executable after rollback. A
[target QSDK dummy-service trial](t2-procd-dummy-live-2026-11-29.md) confirmed
that the ten-second fence detects registration inside its window, then found
a completed-action cleanup gap. The disposable service and tmpfs state were
manually cleared, and production `wmeshd` remained unchanged. A new exact
completion receipt and timing guards passed local faults and an exact-helper
relay retest. The retest detected a three-second registration, observed a
sixteen-second registration after the ten-second fence, and cleaned the
disposable service. This proves that an out-of-group registration can occur
beyond the finite check. That earlier rollout mechanism remains disabled. The later root deployment used the existing procd registration and the trusted service init entry. The relay still runs its earlier service. An [inert-service trial](t2-procd-executable-respawn-2026-11-29.md) subsequently exercised executable replacement and restoration under one persistent procd registration.

The retained MLO AP lease now requires two live, exact-identity bridge
rollback watchers. Local fault tests kill the primary watchdog and show the
backup detaching the parent at its deadline. The [root T2 rehearsal](t2-mlo-probe-runner-target-2026-11-29.md)
verified process cleanup and exercised installer readback and removal inside
a temporary chroot. Source-bound fallback probes returned 10/10 before and
after installation. Boot recovery, live bridge attachment, two-link association
and forwarding under link loss still require target trials.

On the installed EHT160 backhaul, [paired station readbacks and iperf3
measurements](t2-paired-rate-readback-2026-11-29.md) found 1.797 Gbit/s
root to relay and 1.435 Gbit/s relay to root in separate 20-second runs
with eight TCP streams. Under a paced 100 Mbit/s load all 28 paired PHY
readbacks agreed. Idle root-to-relay readbacks agreed once in twelve samples.

The [quiet-field replay](t2-v2-quiet-field-replay-2026-11-29.md) scored
1,793 eligible relay observations with the frozen RSSI fixture. It recorded
zero alerts across 3,584 seconds with complete probe delivery. Natural outage
recall and performance at an independent site remain open.

The [trained V2 model](v2-trained-synthetic-2026-11-29.md) used 216,000
synthetic observations. Its frozen integer scorer warned before 53 of 223
synthetic fades and 0 of 100 abrupt outages, with 24.51 false alerts per
simulated router-day. The [ARM64 replay](t2-v2-trained-arm64-parity-2026-11-29.md)
produced the same output bytes on the host and root T2 for 29 relay status
samples. The model missed its simulation target and remains offline.

The T2 relay's supplicant BSS record for its current root advertised SAE
and reported RSN element `30140100000fac040100000fac040100000fac08cc00`.
The explicit `ieee80211w` field was absent. The parent trial now checks
the advertised AKM and protected management frame bits from the RSN
element. Conflicting values withhold security proof. The observed entry
was 92 seconds old, beyond the three-second trial window. Linux tests also
cover a newly observed scan result and recovery when a failed candidate
association loses its supplicant network ID. A hardware transfer between
two distinct parent nodes is still outstanding.

The [deterministic client-path game](roam-game-synthetic-2026-11-29.md)
exercises explicit Wi-Fi 6/7, one/two-radio and optional MLO assumptions,
finite per-hop queues, cutover drops and traffic-gap arithmetic. Its six
scenarios are synthetic and do not satisfy the real roaming or MLO gates.
The [incident status contract](../design/incident-status-contract.md) adds
read-only GPS degradation and guarded RF/management anomaly classification.
Current Reports lack the counter-presence and PMF rejection evidence needed
for a live jamming or attack verdict. GPS status does not gate deterministic
forwarding, and incident status does not actuate a radio or parent switch.
The runtime audit found that `HealRelocate` constructed a targetless steering
request that the dispatcher always rejected. Candidate code now leaves that
weak-link signal advisory and reports `deferred_to_verified_parent_trial` in
status. A node parent move still requires the separate exact-target trial;
no client BTM or association outcome follows from this change.

The real-client throughput runner now attests that its source address, server
route and latency route use the associated Wi-Fi device before and after each
run. Client roaming probes can bind their raw ICMP socket to that device and
the analyzer rejects another interface. Neither tool creates a client or a
field result.

The [read-only router-as-client capacity audit](t2-router-as-client-capacity-plan-2026-11-29.md)
found a possible temporary root managed station on an independent 6 GHz
radio, but the relay client AP requires a dedicated EAP test identity and the
two AP widths differ. A guarded, unbridged trial could measure one real
over-air AP path if those preflights pass. It would still not prove consumer
client throughput or roaming; no VIF or route was changed in the audit.

The opt-in controller and agent now evaluate authorized, PMF-protected clients
on explicitly configured fronthaul APs. Each role independently selected a
stronger same-ESS neighbor and verified service resumed in the
[OpenWrt guest](openwrt-client-roaming-2026-11-29.md#autonomous-controller-and-agent-trials).
The protected [T2 trial](t2-protected-btm-root-2026-11-29.md) failed target authorization.

The [T2 parser smoke test](t2-client-station-readback-2026-11-29.md) verified
the authorized relay station on root's backhaul AP and rejected a nonexistent
station. It is local readback proof, not a client roaming trial.

The [fresh-seed temporal AI game](ai-game-temporal-2026-11-29.md) froze a
12-feature model before evaluating a second synthetic world. It warned on
0/15 fading incidents versus 3/15 for its frozen deterministic comparator;
both failed the predeclared recall gate. The candidate model was rejected
without device deployment. Neither result establishes field accuracy.

The [negative-condition replay](t2-ai-negative-replay-2026-11-29.md) aligns
1,793 one-hour relay status rows and 449 loaded A/B/A host samples with
reply-complete source-bound probes. The earlier live relay status had zero
anomaly/degrading flags on its aligned negatives. The A/B/A run lacked a
concurrent relay classifier trace, so its live false-alarm rate is unknown.
Root AP inactive-time stayed at 300,000 ms despite delivered probes and
would trigger a counterfactual silence rule on 216/216 eligible loaded pairs;
that counter is unsuitable as a relay client-silence label. No natural
positive incident or V2 field accuracy result follows from this replay.

A separate [brief live load capture](t2-ai-brief-live-2026-11-29.md) retained
30 valid relay status rows, including seven during 1.345 Gbit/s router TCP,
and a 600/600 device-bound 100 ms radio trace with no timing misses. The
installed daemon reported zero anomaly/degrading flags; offline V2 feature
extraction produced 30/30 rows, but duration and survey remained absent in
all 30 and no V2 inference ran. This adds a measured negative condition,
not positive recall or a field-qualified predictor.

A subsequent [V2 shadow scorer and synthetic replay](t2-v2-shadow-inference-2026-11-29.md)
now decode a schema-verified 27→16→8→3 integer model into an opt-in trace
with sequence, model hash, feature presence, logits and class. Its seeded
100-quiet/100-fade simulation recorded 0 quiet alarms and 53 early synthetic
fade warnings, with duration/survey missing throughout. The model output
does not affect live flags. No natural positive field event has been scored;
field accuracy remains unqualified.

A [bounded online shadow adapter](t2-v2-online-shadow-adaptation-2026-11-29.md)
can adjust only the model's output head after a matching local deterministic
event and later independent, source-bound traffic outcome. It rejects
suspected attacks, injected faults, model-influenced actions, ambiguous probe
windows and missing required counters; updates have drift, flash-write and
frozen-holdout guards. Its clean/adversarial replay is synthetic, and the
adapter has no qualified daemon outcome feed or live actuator. No field accuracy or continuous
on-device learning result is claimed yet.

An opt-in [runtime deterministic evidence stream](../design/online-shadow-runtime-evidence.md)
now records exact boot, radio, peer, interface, rule bits, V2 features and
source/route readback. It explicitly marks independent outcome and action
journal absent and cannot feed the online adapter until those collectors and
a versioned, multi-device field holdout are qualified.
The probe tool now has a strict, source-bound 100 ms evidence mode, and the
adapter requires a complete same-identity action journal. The daemon has no
producer for that journal, so this still does not enable field learning.

The [bidirectional fairness game](bidirectional-fairness-game-2026-11-29.md)
uses fresh, source-bound capacity, demand, goodput, latency, loss and path
identity to propose a temporary cap only after sustained simultaneous
contention. Its 10,000-epoch gain is synthetic; there is no production
actuator or field-qualified adaptive policy. The
[field AI provenance audit](t2-deauth-field-ai-provenance-2026-11-29.md)
replayed the actual ten injected deauth trials with the independent relay
probe. It found two three-miss traffic outages and eight apparent precursor
rows, all attributable to forced faults. There are zero qualified natural
positive field events, so V2 field accuracy remains unmeasured.
The [exact-peer counter audit](t2-ai-counter-provenance-2026-11-29.md) also
confirmed that this QSDK driver does not report TX/RX peer duration or usable
channel survey fields on the active relay link. Radio-wide `athstats` and
allocated TDMA slot time cannot substitute for measured peer airtime. The
candidate now preserves survey presence flags so a missing busy counter is
never treated as zero utilization.

The [bounded EHT160 throughput diagnostic](t2-throughput-cpu-2026-11-29.md)
reproduced 1.445 Gbit/s relay-to-root router TCP with zero retransmits and
350/350 device-bound 100 ms replies on each of four paths. Loaded direct
radio RTT was about 4 ms p95, while the `wantastic0` management overlay rose
to about 59 ms p95; the queueing location is not isolated. CPU snapshots do
not establish a processing ceiling or a safe throughput actuator. This is
not client goodput or a maximum-capacity result.

The [three-triplet traffic-only A/B/A campaign](t2-capability-queue-trial-2026-11-29.md)
met its instrumentation gate: four interface-bound probes each returned
3,300/3,300 replies with valid timing, and QSDK and host samplers covered the
phases. Capacity-derived sender pacing improved the weaker TCP direction in
all triplets, but the predeclared combined gate failed all three because
direct-radio tail RTT regressed or overlay p99 spiked to 432/391 ms. No
production pacing, TDMA or queue actuator is qualified or deployed.

The [MLO management-route audit](t2-mlo-management-route-audit-2026-11-29.md)
found both router management IPs and the apparent Ethernet forward reached
through host tunnels. It therefore does not establish an independent
host-reachable recovery path for another active MLO AP rearm. The retained
root MLD links remain inert and the relay MLD has no associated link.

The [MLO survivor readback test](t2-mlo-survivor-readback-2026-11-29.md)
now rejects stale, wrong-channel or unrelated supplicant links before they
count as active. A Linux socket sequence exercises both links up, either
link lost, return and both down without mutating a radio. It proves status
accounting only; the live two-link forwarding gate remains open.

A guarded [AP BSS fault-transition API](mlo-ap-link-fault-reconcile-2026-11-29.md)
now requires a verified surviving BSS and independent fallback before
re-adding a missing BSS, and rolls back if repair takes down its partner.
Fault-injection tests pass. It has no daemon caller or T2 survivor trial;
the earlier MLO link-loss failure remains the hardware result.

A [retained-VIF BSS lease](../design/mlo-retained-bss-lease.md) now checks the
existing root MLD interfaces against exact current-boot identity, channel,
bridge, EHT capability and fallback readback. It cannot serve as a creation
receipt or authorize netdev deletion. The retained parent still needs a
separate guarded bridge attach; relay MLO association and survivor traffic
remain unproved.

The [relay netifd reconciliation trial](t2-relay-netifd-reconcile-2026-11-29.md)
found stale `.1` operating state after the `.2` LAN migration. The guarded
`ifdown/ifup lan` trial reconciled UCI, kernel and netifd to `.2`, and both
post-trial 100 ms radio traces returned 300/300 replies. QSDK restarted Wi-Fi
VIFs and the rollback watcher aborted while `br-lan` was absent. This method
failed its safety gate and does not establish wired client forwarding.

A [replacement guard](t2-relay-netifd-guard-repair-2026-11-29.md) now keeps
rollback pending through transient bridge absence and retains a boot hook
until exact restoration is verified. Six mock tests pass; it has not been
deployed, and the failed `ifdown/ifup` method remains disallowed.

The [relay virtual-client trial](t2-virtual-client-forwarding-2026-11-29.md)
reached its relay gateway 2/2 but root 0/5. All five packets reached the
relay firewall's final reject path; root's later return lookup also selected
its on-link `br-lan`, without proven delivery to that client. The
[namespace negative control](wired-client-forwarding-negative-control-2026-11-29.md)
likewise proves that a local relay ping can pass while end-to-end client
forwarding fails. This is a measured failure of the current routed profile,
not a physical four-address or wired-client result.

A [read-only four-address feasibility audit](t2-fouraddr-feasibility-2026-11-29.md)
confirmed the active relay STA remains outside `br-lan` with four-address
mode disabled. The earlier isolated four-address transport pilot did not
prove downstream client forwarding. Relay's active 5 GHz client AP and root's
5 GHz backhaul AP occupy incompatible channels for same-radio concurrency.

The earlier DHCP audit found root's pool included relay gateway `.2` and
overlapped relay's pool. The [guarded split](t2-dhcp-pool-split-2026-11-29.md)
now makes the live IPv4 pools disjoint and excludes both router addresses.
Both routers still use the same client `/24`; DHCP separation alone does not
repair client forwarding, return routing or address continuity on roam.

The [source-bound routed fallback lab](routed-client-fallback-lab-2026-11-29.md)
reproduces the relay firewall and root return-route failures, then restores
bidirectional client traffic with a distinct relay subnet and scoped route.
Its planner rejects the current shared T2 client `/24` and missing route or
firewall proof despite the now disjoint DHCP ranges; no fallback
configuration has been applied to either router.

A [guarded disposable live T2 trial](routed-client-live-t2-2026-11-29.md)
placed a virtual client in a distinct relay subnet with exact scoped firewall
rules and a root return route. Concurrent source-bound 100 ms traffic passed
100/100 in each direction; post-cleanup radio probes passed 30/30 each way.
The route, rules, namespace and veth were removed, with boot/config/daemon
identities unchanged. This proves a possible L3 path on the T2 pair, but no
physical client, roaming continuity, qualified production route lifecycle or wired
failover.

An opt-in [routed-client lifecycle](../design/routed-client-lifecycle.md)
now writes a durable local intent before installing scoped routes or firewall
rules, verifies their readback, and withdraws on stale evidence or drift.
Its planner distinguishes client and management prefixes and requires exact
client DHCP/gateway proof. The daemon does not construct this manager yet;
authenticated two-node coordination and a qualified client DHCP scope remain
missing, so the live routers still use their original client path.

The [authenticated routed-client contract](../design/routed-client-authenticated-contract.md)
adds an opt-in v3 Report claim for exact client prefix, gateway, BSSID and
DHCP/lease generations, plus prepare/commit/withdraw acknowledgments and
controller root-readback admission. A durable controller claim ledger now
rebuilds prefix ownership and replay-blocking tombstones after restart. It
rejects overlapping prefixes, changed peer identity, generation rollback and
same-revision store tampering in software tests; release requires fresh exact
root/relay absence proof. The installed daemon does not enable this ledger or
supply a route executor. An independent release-proof collector, two-node
transaction coordination and physical-client qualification are still required.

An opt-in [two-node routed-client transaction layer](routed-client-transaction-qualification.md)
now sequences exact relay prepare, root return-route commit, bidirectional
source-bound probe and withdrawal through independent proof and watchdog
interfaces. Restart, duplicate, drift and safety-downgrade tests pass. The
daemon does not yet construct this coordinator or supply physical-client
DHCP/lease and root readback collectors, so neither live router actuates it.

An [isolated live DHCP/L3 trial](t2-relay-client-dhcp-lab-2026-11-29.md)
used a temporary relay bridge and standalone DHCP server to lease `.201.10`
with gateway `.201.1`. A virtual client reached root 3/3 in each direction;
the bridge, route, rules and server were removed. Since `ath3` and the
production `br-lan` did not participate, this remains a laboratory result
on the real routers, not qualification of client AP forwarding.

A later [guarded same-bridge trial](t2-same-brlan-dhcp-trial-2026-11-29.md)
attached a virtual client to the relay's actual `br-lan`. Packet capture
confirmed a `.201.10` lease from `.201.1`, no observed legacy `.200` offer to
an unknown test MAC, and 100/100 routed replies in both directions at 100 ms
(p95 3.203/3.417 ms). The relay watchdog reported drift after the ten-second
probes and restored the baseline; its failing predicate was not retained.
This establishes a short virtual-client packet path, while the 60-second
stability gate and physical `ath3` client service remain unproved.

The next [guarded full-minute virtual-client trial](t2-same-brlan-dhcp-minute-2026-11-29.md)
passed exactly 600/600 timed 100 ms probes each direction on the actual
relay `br-lan`, with p95 2.727/3.209 ms and no path drift. The watchdog and
explicit cleanup overlapped near the deadline, but subsequent readbacks
verified full rollback. A later 18:21–18:22 overlay management interruption
recovered without intervention and has no identified cause. This qualifies
one minute of virtual-client L3 forwarding, not uninterrupted management,
physical `ath3` client service or a production DHCP migration.

The opt-in [parent service sampler](../design/parent-service-sampler.md) now
requires source-bound, acknowledged upload and exact-length download evidence
under one deadline, plus association and route attestations around both
transfers. The improvement gate compares the weaker direction and rejects
material regression in either direction or connect latency. This is a
software-qualified decision contract. A [direct-backhaul endpoint trial](../qualification/parent-service-2026-11-29/README.md)
on the installed T2 pair completed one 32 MiB transfer each way at 654/595
Mbit/s with a 1.872 ms connect time and 200/200 valid concurrent 100 ms probes
on each of four paths. The temporary endpoint, firewall rule and probe
binaries were removed. An alternate-parent hardware trial has not passed.

An experimental discovered-target mode can advertise one fresh, compatible
scan BSSID without a fixed target flag; the controller still needs independent
AP ownership proof and the agent rechecks that exact BSSID before a trial.
An additional opt-in degraded-link exploration gate can propose that exact
target even when its rootward path has more hops, but only when the agent
advertises a configured source-bound service comparison. Software tests cover
the degraded direct-link case, a healthy-link rejection and an unrooted
alternate rejection. No such trial has passed on hardware.
This software path has not selected or switched to an alternate parent on T2.
The [5 GHz alternate-BSS audit](t2-alternate-5ghz-bss-audit-2026-11-29.md)
found root `wmbh1` has matching SSID and SAE/PMF, but relay's current 6 GHz
STA PHY cannot tune to 5745 MHz. Its 5 GHz PHY already hosts `ath1` on
another channel and permits only one channel; root `wmbh1` also belongs to
the same node. It is not an eligible target for this station or evidence of
an alternate-parent node switch.

The protocol's decisions must use fresh capability and operating-state reports:
radio count, bands, current and supported widths when exposed, AP ownership,
actual association, MLO link membership, security, candidate age and loaded
link measurements. Missing evidence means an unavailable optimization, not a
reason to infer capability. Throughput, latency and recovery are measured
separately so one favorable metric cannot conceal another regression.

A [single loaded T2 process sample](t2-22c49f1-daemon-efficiency-2026-11-29.md)
measured candidate `wmeshd` CPU at 0.56% of one core on root and 2.36% on
relay across a 35-second envelope containing 20 seconds of bidirectional
traffic; median RSS was 12.4/12.9 MiB. This is daemon cost on this pair, not
whole-router CPU, power, or a cross-device guarantee. The same run measured
1.232/0.139 Gbit/s bidirectional router-to-router goodput, reinforcing that
direction asymmetry remains unresolved.

The [guarded native QSDK TDMA trial](qsdk-native-tdma-live-ab-2026-11-29.md)
stopped when this firmware rejected a live disable write with an I/O error;
the enabled setting and forwarding remained intact. There is no disabled-state
throughput result. A [bounded TCP/UDP path diagnosis](t2-bidir-udp-diagnosis-2026-11-29.md)
achieved 400 Mbit/s UDP in each direction with under 1% receiver loss while
four-stream TCP remained asymmetric at 1.244/0.241 Gbit/s. The 600/600 Mbit/s
UDP request was not generated at that rate, so it does not establish maximum
MAC capacity. The TCP bottleneck and scheduler contribution remain unproven.
The [read-only PTMP diagnostic](t2-ptmp-readonly-2026-11-29.md) found one
associated root station but no reported nl80211 airtime weight. The candidate
now exposes `tdma status`/`plan` and gates weight writes behind an
experimental flag; no station weight was changed. This QSDK firmware has not
provided a readback-qualified runtime scheduler actuator.

An [instrumented four-stream TCP run](t2-tcp-path-profile-2026-11-29.md)
measured 1.347/0.196 Gbit/s relay-to-root/root-to-relay with no retransmits;
paired 100 ms probes had zero loss and p99 round-trip latency below 7 ms.
Socket backlog, process CPU, and interface counters did not establish the
bottleneck. A [five-run pacing sweep](t2-tcp-pacing-sweep-2026-11-29.md)
then achieved 0.800/0.800 Gbit/s with 200 Mbit/s per iperf3 stream and zero
retransmits, versus 1.089/0.412 and 1.247/0.318 Gbit/s in unpaced brackets.
The paced run had 100 ms probe p99 round-trip latency of 6.07/6.47 ms and
zero probe loss. This is a test-generator setting on router-to-router traffic,
not an adaptive router policy or a nearby-client throughput result. A
production policy needs a capability-derived, load-aware control and hardware
qualification across changing traffic mixes before any throughput claim.

A [guarded relay-egress queue trial](t2-relay-egress-qdisc-trial-2026-11-29.md)
verified that Linux `tc` intercepted backhaul egress on this T2 firmware. A
temporary cap derived from fresh separate-direction results changed one
bidirectional TCP run from 1.349/0.183 to 0.620/0.909 Gbit/s
relay-to-root/root-to-relay, with aggregate goodput essentially unchanged.
The throughput and `tc` values were terminal readings rather than saved raw
outputs. The original `noqueue` was restored byte for byte; both source-bound
100 ms probe streams returned 800/800 replies and independent overlay checks
returned 258/258 per router. This is one diagnostic B/A sequence. It does
not establish a safe adaptive shaping policy, client performance, or maximum
throughput.

A [raw-captured guarded cap sweep](t2-fairness-sweep-2026-11-29.md) repeated
the direction split at three capability-derived temporary caps. In its valid
850 Mb/s confirmation, weak-direction TCP goodput rose from 463 to
727 Mb/s, but root-source loaded RTT p95 rose from 5.471 to 8.033 ms;
aggregate goodput stayed near 1.52 Gb/s. Both 100 ms probes returned
1,100/1,100 replies. The first three cap runs lacked radio probes because
BusyBox lacked the launcher's `setsid`; their saved throughput JSON does not
qualify latency. This tradeoff does not pass a combined throughput/latency
policy gate.

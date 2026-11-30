# Pending landing page copy

Apply these edits to the existing page when the advertised features meet their release targets. Keep the current design and animations. Use `https://aiwifimesh.wantastic.app/` as the canonical URL when publishing.

| Page element | Copy |
|---|---|
| Hero heading | CyberAntennas AI-Powered Wi-Fi Mesh |
| Hero description | An adaptive Wi-Fi mesh protocol built for secure wireless networking. |
| SEO and social title | CyberAntennas \| AI-Powered Wi-Fi Mesh Protocol |
| Search and social description | Explore cameshd, an open-source AI-powered Wi-Fi mesh protocol for Qualcomm QSDK routers. See measured Wi-Fi 7 throughput, wired failover and on-device learning. |

## Performance on two CyberAntennas T2 routers

**Node-to-node throughput.** On a 6 GHz, 160 MHz WPA3 backhaul, eight TCP streams delivered 2.445 Gbit/s from the access point to the relay and 2.458 Gbit/s in reverse. With pacing, the same link carried 2.15 Gbit/s in each direction in separate runs, with loaded p95 round-trip latency of 10.5 and 10.0 ms. [Peak throughput](validation/t2-backhaul6-bilateral-rps-root-2026-11-30.md) · [Paced throughput and latency](validation/t2-backhaul6-paced-root-2026-11-30.md)

**Wi-Fi client throughput.** A T2 acting as a four-stream Wi-Fi 7 client on 5 GHz at 80 MHz reached 1.685 Gbit/s upload and 1.658 Gbit/s download across separate TCP runs. Loaded p95 round-trip latency at peak upload was 35.1 ms. Over two wireless hops, the T2 client delivered 1.035 Gbit/s upload and 1.002 Gbit/s download, with loaded p95 round-trip latency below 9.5 ms in both directions. [Single-hop upload](validation/t2-fronthaul5-direct-2026-11-30.md) · [Single-hop download](validation/t2-fronthaul5-mtu-root-2026-11-30.md) · [Two-hop results](validation/t2-fronthaul5-routed6-2026-11-30.md)

**Wired failover.** A WPA3 Wi-Fi client kept its TCP connection through ten Ethernet outages and ten restores. New connections received replies over Wi-Fi within 0.777 seconds of every loss and over Ethernet within 4.847 seconds of every restore. The longest gap between replies on the established connection was 1.948 seconds. [Failover measurements](validation/t2-production-air-client-root-2026-11-30.md)

**Client roaming.** A managed T2 station completed ten protected WPA3 handoffs between two BSSIDs on one physical AP. The median TCP reply gap measured at the AP was 1.267 seconds. In one subsequent handoff on the current build, the access point authorized the target within 0.93 seconds of the invitation. The client measured 1.80 seconds between successful TCP probes, down from 2.70 seconds with the previous fixed wait. Roaming across two physical APs still needs a field measurement. [Ten-handoff series](validation/t2-managed-protected-roam10-root-2026-11-30.md) · [Updated software trials](validation/evidence/t2-managed-sae-grace-2026-11-30/README.md)

## On-device learning

Each relay uses its deterministic link-health rules to teach a local model. On one physical T2, the adaptive model agreed with 16 of 17 healthy readings. A local learning update took a median of 3.1 microseconds on that relay in alpha.15. In two controlled AP outages, neither the frozen model nor the deterministic rules warned before payload loss. The station detected both disconnections after loss began. [Outage measurements](validation/t2-field-prequential-2026-11-30.md) [On-device measurements](validation/t2-live-rule-prior-2026-11-30.md) · [Congestion forecast comparison](validation/t2-congestion-transfer-2026-11-30.md)

A seven-feature service-congestion predictor gave 9.11 and 8.63 seconds of warning before two of three slowdowns on the same T2 pair. It also warned in 11 of 63 quiet windows (17.5%). The model and thresholds were frozen before the run and scored on the recorded radio observations. [Congestion measurements](validation/t2-congestion-third-2026-11-30.md)

On a separate 5 GHz, 80 MHz client link, the same frozen predictor missed all three measured slowdowns and gave zero false warnings in 18 quiet windows. An earlier model detected all three, with 2.42–6.44 seconds of warning and one false warning. A later predictor used full-resolution transmit and receive traffic counters. In a separate 5 GHz holdout it warned 2.38 and 6.13 seconds before two of three slowdowns and gave four false warnings in 32 quiet windows. A simple load threshold caught one slowdown and gave seven false warnings. [Native-rate field measurements](validation/t2-native-demand-5ghz-2026-11-30.md) [5 GHz field run](validation/evidence/t2-demand-prospective5-2026-11-30/result.json)

## Simulation results

Across 2,400 held-out simulated episodes, the learner matched the current deterministic rule on 97.60% of eligible readings, including 77.63% of readings from degrading links. In a separate Wi-Fi 7 simulation, disabling delivery on the active 5 GHz link for four seconds left both links associated. The surviving connection returned 19 of 80 probes during the outage and all 178 afterward. [Learning results](validation/t2-local-rule-memory-2026-11-30.md) · [Multi-link simulation](validation/evidence/mlo-rf-medium-preflight-2026-11-30/README.md)

In a two-path OpenWrt simulation, the running daemon restored a dedicated service route in 2.44 seconds when the primary stopped forwarding. Starting the daemon during an existing outage restored the route in 2.16 seconds. Both runs used a pre-associated standby radio. [Service recovery simulation](validation/evidence/agent-service-route-2026-11-30/README.md)

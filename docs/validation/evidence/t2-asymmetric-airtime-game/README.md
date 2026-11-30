# Asymmetric TX/RX airtime simulation

Using the traffic-weighted PHY fallback improved mean aggregate delivery in every directional scenario on both seeds. **Mixed-direction gain was 2.51–2.57%, with a 0.87–1.06% reduction in mean slowest-client delivery.** Directly measured airtime and equal-airtime controls produced identical results under both planner revisions. These are synthetic AP scheduling results with saturated demand.

Each fixed seed generated 2,400 independent radio episodes. The same set of 2–6 peers, independently drawn directional rates, non-PHY efficiency and mid-episode change was replayed under each traffic and telemetry profile for each revision. Across the two seeds there are 4,800 distinct radio scenarios. Replays of a scenario under different traffic mixes or planners are paired comparisons. A peer's mixed AP TX byte share was drawn from 5%, 25%, 50%, 75% and 95%; the rest was AP RX. The simulator served fixed 100-byte quanta, charging TX and RX separately to a shared time budget. It supplied separate cumulative byte and duration counters. With duration telemetry excluded the planner had only the observed directional byte mix and PHY rates. The decision from one completed epoch applied to the following epoch. [Simulator](../../../../tools/airtime-game/directional.go)

| Seed | Traffic viewed at AP | Old → new mean aggregate (Mbit/s) | Change | Old → new mean slowest client (Mbit/s) |
|---|---|---:|---:|---:|
| 261201 | TX only | 2,265.24 → 2,349.96 | +3.74% | 247.01 → 245.13 |
| 261201 | RX only | 2,246.96 → 2,330.61 | +3.72% | 253.67 → 250.47 |
| 261201 | Mixed | 1,616.70 → 1,657.31 | +2.51% | 192.60 → 190.93 |
| 261202 | TX only | 2,260.25 → 2,343.16 | +3.67% | 240.68 → 237.97 |
| 261202 | RX only | 2,270.13 → 2,355.60 | +3.76% | 244.31 → 242.11 |
| 261202 | Mixed | 1,628.13 → 1,670.00 | +2.57% | 186.67 → 184.69 |

The minimum airtime fraction across all revised PHY-only runs was 5.53%, compared with 5.62% across the previous runs. The weakest-client column is the per-episode sorted minimum, averaged over the seed. Only mean aggregate throughput consistently rose. The simulation gives the scheduler ideal control of a common uplink/downlink time budget. Hardware support for directional scheduling, observed MCS/NSS, retransmissions and queueing delay require independent field evidence.

## On-device check of the estimator

A temporary ARM64 build of `cameshd` from revision ad7a6397 sampled the existing T2 root AP and enrolled 6 GHz peer through the normal `tdma plan -interfaces wmbh0 -sample-ms 1500` command. Each check ran during a separate 32 Mbit/s TCP transfer. The installed daemon kept its stock settings. The planner observed one active station and kept its neutral weight at 256. [Exact inputs and on-device decisions](t2-plan.txt) · [Root sending](field-plan-tx.json.gz) · [Relay sending](field-plan-rx.json.gz)

| Traffic at root | Measured TX / RX bytes | Reported TX / RX PHY (Gbit/s) | Previous arithmetic estimate | New traffic-weighted estimate |
|---|---:|---:|---:|---:|
| Predominantly TX | 6,305,588 / 26,598 | 4.2112 / 1.9872 | 3.0992 | 4.1914 |
| Predominantly RX | 79,992 / 6,305,588 | 6.3760 / 1.9872 | 4.1816 | 2.0044 |

The independent replay of total bytes divided by the estimated directional airtime matched both router outputs in integer units of 100 kbit/s. These are PHY estimates for the observed traffic mix. The 4,800-group simulation measures the scheduling effect with competing peers. Competition on a physical multi-station AP remains unmeasured.

## Reproduction

Use the exact simulator source at 90aca857 with planner 81e73760 for the arithmetic baseline and 30329d2a for the traffic-weighted fallback. For each planner, run the commands below. When replaying the old revision use a disposable checkout and copy only `tools/airtime-game/{main.go,directional.go,directional_test.go}` from 90aca857. Neither comparison modifies planner code. The original seed/default invocation also produced byte-identical output before and after the simulator extension on both revisions.

```sh
go test ./tools/airtime-game
go run ./tools/airtime-game -directional -episodes 2400 -seed 261201
go run ./tools/airtime-game -directional -episodes 2400 -seed 261202
```

All controls, episode counts and minimum shares are included in the four outputs. [Old 261201](old-261201.json) · [New 261201](new-261201.json) · [Old 261202](old-261202.json) · [New 261202](new-261202.json)

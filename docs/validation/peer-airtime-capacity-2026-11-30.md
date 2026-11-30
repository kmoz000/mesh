# Adapting station weights to the capacity of competing peers

The earlier airtime planner gave links with the same signal and demand the same efficiency score above 204.8 Mbps. The revised planner compares each active peer with the fastest active peer on its AP interface. It uses bytes delivered per microsecond of radio airtime when all active stations have both byte and duration deltas. With incomplete duration coverage it compares reported PHY rates across that interface. The planner reports which source it used. Reassociation, a different interface index, an incompatible byte-counter width or a reset invalidates the affected interval. Valid 32-bit byte rollovers retain the traffic sample. [Planner](../../internal/ptmp/planner.go) · [Regression cases](../../internal/ptmp/planner_test.go)

The normal command on the root T2, with one active station on the 6 GHz backhaul, read an average of the reported TX and RX PHY rates of 4,181.6 Mbps and proposed keeping its neutral weight of 256. The temporary ARM64 binary used source revision `acde02f`; it ran in read-only mode and was removed after measurement. The single-peer result only exercises driver collection and the planner entry point. [Native output](evidence/peer-airtime-capacity/root-live-plan.txt)

For drivers with incomplete airtime counters, the planner now uses the TX and RX bytes carried during the interval. The estimated rate is total bytes divided by the sum of TX bytes / TX PHY and RX bytes / RX PHY. A fast idle direction cannot inflate the estimate for a busy slow direction. A missing PHY rate in a direction that carried bytes makes its estimate unavailable. On 4,800 simulated peer groups, aggregate throughput improved 2.51–3.76% over the arithmetic PHY mean. The mean throughput of the slowest client declined 0.76–1.26%. [Directional simulation and controls](evidence/t2-asymmetric-airtime-game/README.md)

## Saturated multi-client simulation

A one-second synthetic epoch distributes airtime in proportion to the current weights. Two to six clients always have data to send. Each has a scenario-specific PHY rate and a payload efficiency between 35% and 85%. Halfway through the 40 epochs, a new radio state is drawn for each client. The planner sees the counters from a completed epoch before choosing the following epoch's weights. There is no simulated ACK queue, contention with other networks, client latency or rate-control feedback.

The development seed was 261201. A larger capacity bonus increased aggregate traffic but reduced the throughput of the slowest client by roughly 10% on that seed. The selected bonus is capped at half the neutral efficiency score. The held-out seed 261202 ran 2,400 independent client groups. Each group replayed with and without airtime telemetry and with equal weights as a control. The figures below average across groups. The slowest client is selected by its total delivered bytes over all 40 seconds. [Held-out results](evidence/peer-airtime-capacity/heldout.json) · [Earlier planner on identical scenarios](evidence/peer-airtime-capacity/baseline.json)

| Planner and available counters | Mean aggregate Mbps | Mean slowest-client Mbps |
|---|---:|---:|
| Equal airtime | 2,100.66 | 257.21 |
| Earlier planner, either profile | 2,112.55 | 257.13 |
| Revised planner, PHY only | 2,343.51 | 245.84 |
| Revised planner, measured airtime | 2,346.55 | 245.60 |

Against the earlier planner, mean aggregate output increased 11.1% with measured airtime, and mean slowest-client output fell 4.5%. The results quantify the allocation tradeoff for this workload. They do not measure hardware throughput or show a single client exceeding 2 Gbps. The existing Linux station weight writer still requires matching prior-weight readback and explicit activation.

Reproduce the revised result from the repository root.

```sh
go run ./tools/airtime-game -seed 261202 -episodes 2400 | diff - docs/validation/evidence/peer-airtime-capacity/heldout.json
```

To run the identical game against the earlier planner, use a temporary module.

```sh
scratch=$(mktemp -d)
mkdir -p "$scratch/internal/ptmp" "$scratch/tools/airtime-game"
git show b6da24a:go.mod > "$scratch/go.mod"
git show b6da24a:internal/ptmp/planner.go > "$scratch/internal/ptmp/planner.go"
cp tools/airtime-game/main.go "$scratch/tools/airtime-game/"
(cd "$scratch" && go run ./tools/airtime-game -seed 261202 -episodes 2400) | diff - docs/validation/evidence/peer-airtime-capacity/baseline.json
```

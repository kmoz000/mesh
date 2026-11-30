# Workload-dependent receive steering proposal on a T2

The root T2 ran `cameshd radio rps-plan -window 6s wmbh0` during an existing 6 GHz backhaul transfer from the relay. The relay bound eight TCP streams to 10.98.98.2, targeting the existing root server at 10.98.98.1. iperf3 reported 1.566 Gbit/s receiver goodput over 15 seconds with the stock receive queue masks. [Raw TCP result](evidence/t2-rps-planner-2026-11-30/iperf3.json.gz)

Across two consecutive three-second intervals CPU 2 spent 91.1% and 92.2% of its time in softirq. CPU 1 was 77% busy in both intervals. The planner selected spare CPUs 0 and 3 (mask `0x9`) for the four queues. This differs from the mask `0xb` exercised in the [separate bilateral performance trial](t2-backhaul6-bilateral-rps-root-2026-11-30.md). There is no throughput or latency measurement with the proposed `0x9` mask in this run. The planner performed no writes, all four queue masks read back zero, and the temporary executable was removed. [Planner output](evidence/t2-rps-planner-2026-11-30/plan.json) · [Final queue readback](evidence/t2-rps-planner-2026-11-30/final)

The development ARM64 executable had SHA-256 `f4f963e45797a7b20a6a4a064a5824e0ba93392bf665b7c36ee33da45ce99aed`. This was a runtime check of the new CLI in the development branch. The alpha.12 package predates the planner.

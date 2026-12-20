# Congestion forecasts on the 6 GHz T2 backhaul

The frozen model warned before all three eligible service slowdowns and issued zero warnings in 41 eligible quiet windows. Earliest warnings preceded independent onsets by 9.413, 8.712 and 9.812 seconds. The model was developed on one 5 GHz session. This prospective capture used the same two physical T2s on their existing 6595 MHz, 160 MHz backhaul with a reported 5,000 Mbit/s local scheduler limit. Each cycle deliberately ramped from moderate to heavy TCP demand. All three cycles used that pattern. [Frozen protocol](protocol.md) · [Exact collection script](collect.sh)

| Method | Eligible episodes warned | Precursor windows warned | Quiet windows warned |
| --- | ---: | ---: | ---: |
| Frozen model emitted by cameshd | 3/3 | 12/12 | 0/41 |
| 5 GHz total-rate rule extrapolated in offline replay | 3/3 | 12/12 | 3/41 |
| Scheduler-specific rule emitted on the T2 | Abstained | No eligible predictions | No eligible predictions |

The model emitted 36 warnings among 87 warmed observations. Some warnings fell during load or in censored windows. The 41 quiet windows overlap and have a full 12 seconds of independently observed healthy service ahead. The hardware-specific rule correctly withheld itself outside its validated scheduler profile. Both the raw measured scores and the abstentions were checked against the frozen digest and reproduced by the independent evaluator. The result supports advisory use for this workload. Natural outages, other sites and abrupt unannounced load changes remain unmeasured. [Scores and coverage](score.json) · [Independent service labels](oracle.json.gz)

The root recorded 94 RF snapshots at two-second intervals, 93 bidirectional native byte intervals, and 1,850 source-bound 1 KiB TCP echoes at 100 ms intervals. Every echo returned the expected payload. 180 transactions exceeded 10 ms, the maximum took 30.465 ms, and maximum scheduler lateness was 9.146 ms. Both time series share a boot clock and all RF timestamps had 10 ms uncertainty. Independent Ethernet management continued during acquisition. The local guard removed the temporary firewall rule and listeners. Both wireless configuration hashes matched baseline and both routers passed their final source-bound Wi-Fi pings. [Raw traces and iperf3 results](capture.tgz) · [Management witness](wired-management.jsonl.gz) · [Root readback](root-after) · [Relay readback](relay-after)

Extract the archive in a private directory and reproduce the result from the repository root. Set `capture` to the extracted directory.

```sh
python3 tools/field-service-eval/evaluate.py --trace "$capture/raw/rf.jsonl" --service "$capture/raw/service.jsonl" --source 10.98.98.1 --destination 10.98.98.2:5206 --service-interface br-lan --outcome congestion --role holdout --provenance controlled --model internal/predict/rule_student.bundle --output "$capture/oracle.json"
python3 tools/field-service-eval/native_demand.py score --rf "$capture/raw/rf.jsonl" --oracle "$capture/oracle.json" --model internal/predict/native_demand_v2.json --verify-emitted
```

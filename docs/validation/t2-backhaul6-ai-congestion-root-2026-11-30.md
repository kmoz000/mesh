# Can the mesh predictor warn before service congestion?

**The released RF model stayed healthy through all three observed congestion incidents on this T2 pair.** Every one of 1,850 source-bound TCP transactions returned the exact 1,024-byte payload. Of those transactions, 221 took longer than 10 ms, with a maximum of 70.047 ms. This was a controlled traffic-load experiment on the live 6595 MHz/160 MHz backhaul. It supplied congestion examples for evaluation, but no outright outage, natural interference or RF fade. [Prespecified outcome definitions](evidence/t2-backhaul6-ai-congestion-root-2026-11-30/assay-plan.md) · [Independent service trace](evidence/t2-backhaul6-ai-congestion-root-2026-11-30/raw/service.jsonl)

| Cycle | Moderate receiver goodput | Heavy receiver goodput | TCP connect-plus-echo p95, moderate / heavy / recovery |
| --- | ---: | ---: | ---: |
| 1 | 0.598 Gbit/s | 1.485 Gbit/s | 8.354 / 34.039 / 7.197 ms |
| 2 | 0.598 Gbit/s | 1.576 Gbit/s | 8.136 / 17.825 / 7.828 ms |
| 3 | 0.598 Gbit/s | 1.647 Gbit/s | 9.132 / 14.391 / 7.771 ms |

The root T2 sampled the exact relay MAC on wmbh0 every two seconds with the published ARM64 cameshd alpha.12 binary and the frozen synthetic bundle. The probe opened a fresh TCP connection from 10.98.98.1 to 10.98.98.2:5206 every 100 ms. Both streams recorded the same root boot ID and kernel uptime. All 94 RF samples arrived in one uninterrupted sequence, the first seven warmed the model history, and all 87 scored rows produced RF class 0 and rule severity 0. There were no missing peer samples. Feature presence was partial: one initial sample had mask 3 and the remaining 93 had mask 995. The RF timestamp uncertainty was 10 ms for 93 rows and 12 ms for one row; a 10 ms evaluation cutoff excludes that row. [RF rows, feature masks, logits and rules](evidence/t2-backhaul6-ai-congestion-root-2026-11-30/raw/rf.jsonl) · [Topology and acquisition identity](evidence/t2-backhaul6-ai-congestion-root-2026-11-30/raw/before)

The outcome was declared before acquisition and the T2 recorded the plan hash before the traffic started. A sliding window of ten independent echo transactions signaled congestion when three or more exceeded 10 ms or failed. Independent episodes required 10 seconds below threshold. Reference scoring identified three onsets at zero-based probe sequence numbers 350, 789 and 1239. The frozen predictor issued no nonhealthy warnings. The separate three-consecutive-failed-echo definition detected zero outages. All transactions met their scheduled-start tolerance and returned within the measurement's 80 ms deadline. The observed differences came from transaction latency; workload start and stop times were retained separately and never supplied forecast labels. [Period measurements](evidence/t2-backhaul6-ai-congestion-root-2026-11-30/periods.csv) · [Workload markers](evidence/t2-backhaul6-ai-congestion-root-2026-11-30/raw/markers)

The published capture command performs shadow inference. Its JSON does not contain a live student prediction; causal pre-update student comparisons use an independent replay. This experiment involved one root, one relay, three short repeats and high signal quality. It cannot establish performance on mobile clients or naturally failing RF links. No radio, queue-mask, TDMA or persistent configuration changed. The root removed its temporary files and verified its original wireless digest, Ethernet carrier and peer reachability. [Unmodified target capture archive](evidence/t2-backhaul6-ai-congestion-root-2026-11-30/raw-original.tgz) · [Reproducible capture command](evidence/t2-backhaul6-ai-congestion-root-2026-11-30/collect) · [Root cleanup](evidence/t2-backhaul6-ai-congestion-root-2026-11-30/cleanup)

### Forecasts against independent service measurements

Three congestion episodes met the threshold specified before acquisition. Of 1,850 complete echoes, 221 took over 10 ms. The seven initial RF samples warmed the model. Of the 87 subsequent forecasts, 12 had a congestion onset 2–10 s ahead, 40 had 12 s of observed healthy service, and 35 were censored. Each of the three episodes had an eligible forecast opportunity. The frozen model and the rule-trained student both warned on **0 of 3 episodes**, with **0 false warnings in 40 negative windows**. The student was scored before each deterministic update in replay. The previous-rule and always-healthy baselines gave the same results. None of the echoes failed. The separate outage score therefore had zero positive episodes. These controlled load changes measure early warning for service congestion on this pair. [Congestion score, including every forecast](evidence/t2-backhaul6-ai-congestion-root-2026-11-30/congestion-score.json.gz) · [Abrupt outage score](evidence/t2-backhaul6-ai-congestion-root-2026-11-30/outage-score.json.gz)

Reproduce the congestion score from the repository root.

```sh
d=docs/validation/evidence/t2-backhaul6-ai-congestion-root-2026-11-30
python3 tools/field-service-eval/evaluate.py --outcome congestion \
  --trace "$d/raw/rf.jsonl" --service "$d/raw/service.jsonl" \
  --model docs/validation/evidence/v2-trained/synthetic.bundle \
  --service-interface br-lan --source 10.98.98.1 --destination 10.98.98.2:5206 \
  --role holdout --provenance controlled --output /tmp/congestion-score.json
```

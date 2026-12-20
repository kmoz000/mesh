# Per-peer learning on a held-out simulation and two T2 routers

The revised learner agreed with the current deterministic rule in **97.60%** of 133,880 eligible windows on the held-out seed. The algorithm in alpha.15 agreed in **96.29%** of those same windows. Both saw each label only after making their prediction. The improvement was largest on degrading links, where errors fell from 765 to 517 out of 2,311 windows. The factory model still led both on this class. [Version 2 results](evidence/t2-local-rule-memory/holdout-v2.json) · [Version 3 results](evidence/t2-local-rule-memory/holdout-v3.json)

| Predictor | Healthy agreement | Degrading agreement | Failing agreement | Overall |
|---|---:|---:|---:|---:|
| Alpha.15 learner | 98.11% | 66.90% | 87.28% | 96.29% |
| Revised learner | 99.00% | 77.63% | 90.29% | 97.60% |
| Frozen network | 95.76% | 89.27% | 42.43% | 89.31% |
| Previous rule | 98.05% | 60.45% | 85.64% | 95.93% |
| Always healthy | 100% | 0% | 0% | 86.40% |

Both learners keep the same frozen network and bounded online weight update. Version 3 also retains up to 24 recently labelled telemetry vectors for each peer. A new observation uses the closest recent label within a fixed distance in signal, retries, failures, TX rate change and inactivity. When no sample qualifies, it uses the linear head. Missing TX failure counts bypass the local examples. A fresh peer session discards both the examples and learned weights. Routing decisions continue to use deterministic rules. [Scoring and update code](../../internal/predict/rule_student.go)

The design was selected on seed 260114. Seed 261130 then supplied 2,400 independent episodes and 288,000 raw two-second observations covering six scenarios. The evaluation excluded 144,516 observations with missing inputs and 9,604 warmup observations. The two versions received byte-identical input and the same full-width deterministic labels. Only 219 episodes contained an eligible degrading window. Correlated windows within an episode measure current-rule imitation and do not establish future outage recall. [Generator and eligibility checks](../../tools/predict-v2-training/current_rules.py)

## Physical replay

Both T2s ran the same temporary Linux ARM64 binary built from source revision `60769fa`, SHA-256 `69661a5f492403d42ef83ff0d063015cfbf04c5e34bac8c2458cc19d73b235f3`. It read the active mesh backhaul at two-second intervals for 24 samples per router. The first seven on each device warmed the feature window. Every eligible label was healthy. On the root both versions agreed on 17 of 17. On the relay both agreed on 16 of 17, where the frozen network disagreed on all 17. All 34 live predictions and update counters matched causal replay. The temporary binaries were removed after sampling. [Root trace](evidence/t2-local-rule-memory/t2-38.jsonl.gz) · [Root replay](evidence/t2-local-rule-memory/t2-38-replay.json) · [Relay trace](evidence/t2-local-rule-memory/t2-39.jsonl.gz) · [Relay replay](evidence/t2-local-rule-memory/t2-39-replay.json)

To reproduce the synthetic comparison and replay one physical trace, run from the repository root.

```sh
d=docs/validation/evidence/t2-local-rule-memory
for v in 2 3; do
  python3 tools/predict-v2-training/current_rules.py --seed 261130 --student-version "$v" > "/tmp/camesh-holdout-$v.json"
  cmp "/tmp/camesh-holdout-$v.json" "$d/holdout-v$v.json"
done
gzip -dc "$d/t2-39.jsonl.gz" | go run ./tools/field-v2-score internal/predict/rule_student.bundle compare-rule-priors | diff - "$d/t2-39-replay.json"
```

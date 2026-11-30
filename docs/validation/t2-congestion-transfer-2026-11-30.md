# Learning a service-congestion forecast from measured outcomes

The first T2 congestion run recorded three independently measured episodes while the RF model and rule-trained student stayed healthy. For a separate service-congestion model, the same capture supplies development labels. It contains 12 positive windows, 40 negative windows and 35 censored windows. Censored examples do not enter the fit. [Source measurements](t2-backhaul6-ai-congestion-root-2026-11-30.md)

The new model keeps the two hidden layers of the synthetic V2 network. Its output head fits a class-balanced ridge regression to the final eight integer activations, with a unit ridge penalty on standardized features. The trainer checks the reconstructed base logits against every selected device prediction before fitting. The router runs its existing integer forward pass with the new 1,302-byte bundle. Class 1 is an advisory congestion warning. Class 0 is healthy. The regular link-health model retains its original weights and meanings.

The fitting run covered a single AP, peer and firmware profile. On its own development examples, the head warned before all three episodes and on four of 40 healthy windows. A baseline that simply warns on any measurable byte rate also anticipated all three episodes and warned on three healthy windows. The fixed schedule makes same-run scores especially easy to fit. The prospective challenge includes steady moderate traffic without escalation and unpaced traffic beginning directly from idle. [Frozen model and training digests](evidence/t2-congestion-transfer-2026-11-30/fit.json) · [Prospective challenge](evidence/t2-congestion-transfer-2026-11-30/holdout-plan.md)

Reproduce the model from the repository root with Go, Python and NumPy.

```sh
d=docs/validation/evidence/t2-backhaul6-ai-congestion-root-2026-11-30
python3 tools/predict-v2-training/fit_congestion.py --legacy-bundle \
  --rf "$d/raw/rf.jsonl" --service "$d/raw/service.jsonl" \
  --model docs/validation/evidence/v2-trained/synthetic.bundle \
  --service-interface br-lan --source 10.98.98.1 --destination 10.98.98.2:5206 \
  --output /tmp/cameshd-congestion.bundle
```

## Prospective physical result

The released ARM64 `cameshd v0.2.0-alpha.13` loaded the frozen 1,302-byte congestion bundle on the root T2. All 2,400 service echoes completed, including 179 taking over 10 ms. There were three qualifying congestion episodes. The head warned 9.31 and 7.91 seconds before the two episodes preceded by moderate traffic. It missed the episode beginning directly from idle. Of 121 RF observations, seven warmed the model, 12 were eligible positive windows, 71 were eligible negative windows and 31 were censored. The negative windows overlap and the counts represent forecast opportunities, not independent incidents. [Per-window outcomes](evidence/t2-congestion-transfer-2026-11-30/holdout-score.json.gz) · [Timestamped workload](evidence/t2-congestion-transfer-2026-11-30/markers.gz) · [Traffic receipts](evidence/t2-congestion-transfer-2026-11-30/load-receipts.json.gz)

| Predictor | Episodes warned | False warnings in 71 healthy windows | False warnings in 13 steady-load healthy windows |
|---|---:|---:|---:|
| New congestion head, live | 2/3 | 18 | 12 |
| Original frozen model, same inputs | 0/3 | 0 | 0 |
| Any measurable byte rate | 2/3 | 15 | 12 |
| Always healthy | 0/3 | 0 | 0 |

The two successful forecasts coincide exactly with the traffic baseline's first warnings. The head added three false warnings beyond that baseline and provided no additional early detections. This same-pair holdout supports keeping the model advisory. [Matched model comparison](evidence/t2-congestion-transfer-2026-11-30/comparison.json) · [Raw RF samples](evidence/t2-congestion-transfer-2026-11-30/rf.jsonl.gz) · [Raw service attempts](evidence/t2-congestion-transfer-2026-11-30/service.jsonl.gz)

To reproduce the comparison from the physical trace:

```sh
d=docs/validation/evidence/t2-congestion-transfer-2026-11-30
python3 tools/field-service-eval/evaluate.py --outcome congestion \
  --trace "$d/rf.jsonl.gz" --service "$d/service.jsonl.gz" --model "$d/congestion.bundle" \
  --source 10.98.98.1 --destination 10.98.98.2:5206 --service-interface br-lan \
  --role holdout --provenance controlled --output /tmp/cameshd-holdout.json
python3 tools/field-service-eval/compare_congestion.py --score /tmp/cameshd-holdout.json \
  --rf "$d/rf.jsonl.gz" --markers "$d/markers.gz" \
  --reference-model docs/validation/evidence/v2-trained/synthetic.bundle
```

## Live advisory scope

For live use, install the service bundle with its adjacent `<bundle>.scope.json` file. Both the agent's V2 shadow trace and `cameshd predict-sample` check the weights digest, observed peer, interface role, frequency, contiguous channel width and telemetry presence mask. Eight consecutive in-profile samples are required. Out-of-profile or unavailable inputs emit `score_available=false` and a reason. The example records the single measured AP-to-peer setup. An operator can supply a different scope based on measurements for the same weights. [Measured scope](evidence/t2-congestion-transfer-2026-11-30/congestion.bundle.scope.json)

New outputs from the congestion trainer carry an explicit service-advisory purpose in the V2 header. The daemon also recognizes the historical untyped bundle by its weight digest. Other untyped V2 bundles retain the trace purpose `unprofiled_v2_shadow`. A profile match describes the observed operating inputs; independent validation is still required to estimate accuracy on those inputs. [5 GHz cross-profile result](t2-crossband-service-head-2026-11-30.md)

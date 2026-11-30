# Learning current deterministic link health from T2 measurements

The opt-in relay agent learns the severity emitted by its local RF rules. In the corrected-teacher T2 session its shadow classifier disagreed with the teacher on **2 of 36** eligible observations. The frozen network disagreed on **14 of 36**. Both directions stayed healthy throughout that session. Always predicting healthy agreed on all 36, so the measurement provides no evidence of better detection of degradation or failure.

| Session and endpoint | Recorded teacher examples (healthy / degrading / failing) | Frozen errors | Pre-update student errors | Previous teacher errors¹ | Always healthy errors |
|---|---|---:|---:|---:|---:|
| Corrected, root | 18 / 0 / 0 | 0 | 0 | 0 | 0 |
| Corrected, relay | 18 / 0 / 0 | 14 | 2 | 0 | 0 |
| Earlier teacher, root | 0 / 0 / 18 | 18 | 3 | 1 | 18 |
| Earlier teacher, relay | 18 / 0 / 0 | 4 | 1 | 0 | 0 |

¹ The previous-teacher baseline uses the frozen prediction for its first observation. Each endpoint starts with a cold student in each session. Scores come from the model state before using the current label. The saved data include 25 rows per endpoint, of which the first seven warm the shared RF history. An earlier paired capture had 36 scoreable windows and no recorded teacher, so it supplied zero supervised examples. These observations reuse one physical T2 pair. None of the corrected labels were degrading or failing. [Per-peer counts and trace hashes](evidence/current-rule-shadow/report.json)

The earlier rule marked the root as failing despite successful probes because the driver reported inactivity alongside received traffic. Its student learned that erroneous label. Current-rule agreement and future service-outage prediction therefore have separate outputs and evaluations. The future-outage model, warnings, radio action paths and published link flags continue to use their existing inputs. [Original and corrected teacher receipts](evidence/v2-trained/teacher-pair.json)

## Agent operation

Fresh relay configurations enable RAM-only rule learning with `wmesh.global.predict_rule_student=1`. The daemon first uses an explicitly supplied `predict_rule_model`, then its configured V2 `predict_model`, and finally its embedded synthetic V2 base. An explicit invalid model produces a configuration error. Set the option to 0 to disable learning. Older UCI files retain their settings. A separate bundle permits an existing V1 predictor to continue operating. The agent status field `current_rule_shadow` shows each active peer's last frozen, pre-update and teacher classes, update count and per-class errors. The live label comes directly from `Predictor.Assess(...).Rules.Severity` after eight eligible samples. The agent never trains this learner from its own predictions.

The learner reuses the frozen network's eight hidden activations and keeps 27 signed 16-bit residual coefficients per radio and peer. A multiclass passive-aggressive update adjusts the teacher and strongest competing output toward a 0.25 margin. Each coefficient stays within ±1.0 in Q8.8 units and a single step is capped at 0.25. The tracker supports at most 32 peers. The state lives in RAM, clears at restart and discards stale peer generations after counter resets, sampling gaps or netdev changes. Current healthy-only results do not establish behavior during independent naturally occurring outages or at other sites.

Reproduce an endpoint score from the exact archived recording:

```sh
gzip -dc docs/validation/evidence/current-rule-shadow/corrected_teacher-relay.jsonl.gz |
  go run ./tools/field-v2-score docs/validation/evidence/v2-trained/synthetic.bundle current-rules
```

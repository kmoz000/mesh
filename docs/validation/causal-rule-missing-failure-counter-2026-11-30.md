# Inferring current link severity during failure-counter gaps

On **36,000 synthetic observations with the TX failure counter hidden**, a previously trained, frozen-in-place student supplied a class for every observation. During the first three missing samples it matched the full-counter deterministic rule **95.52%** of the time. Reusing the last known rule matched **95.18%**. From the fourth through twelfth samples, agreement fell to **89.56%** and **87.92%**, respectively. The deployed cold policy abstains throughout a gap. This evaluation leaves that behavior in place.

| Missing sample since last visible read | Observations | Retained student | Last known rule | Frozen network |
|---|---:|---:|---:|---:|
| 1 (2 seconds) | 4,800 | 96.33% | 95.90% | 88.75% |
| 2 (4 seconds) | 4,800 | 95.69% | 95.33% | 88.60% |
| 3 (6 seconds) | 4,800 | 94.54% | 94.31% | 88.25% |
| 1–3 pooled | 14,400 | 95.52% | 95.18% | 88.53% |
| 4–12 pooled (8–24 seconds) | 21,600 | 89.56% | 87.92% | 86.19% |

All three candidate methods had 100% coverage. The deployed cold policy had 0% coverage, so its accuracy on these rows is undefined. The table below shows errors against each oracle class. Full confusion matrices are available for each gap age and each scenario. [Machine-readable results](evidence/causal-rule-simulation/masked-fallback.json)

| Hidden samples | Method | Healthy errors | Degrading errors | Failing errors |
|---|---|---:|---:|---:|
| 1–3 | Retained student | 276 / 12,499 | 76 / 212 | 293 / 1,689 |
| 1–3 | Last known rule | 279 / 12,499 | 81 / 212 | 334 / 1,689 |
| 1–3 | Frozen network | 543 / 12,499 | 20 / 212 | 1,088 / 1,689 |
| 4–12 | Retained student | 942 / 18,025 | 134 / 375 | 1,180 / 3,200 |
| 4–12 | Last known rule | 882 / 18,025 | 274 / 375 | 1,453 / 3,200 |
| 4–12 | Frozen network | 821 / 18,025 | 42 / 375 | 2,120 / 3,200 |

The complete rule differed from the last known rule in only 694 of the first 14,400 masked rows, and in 2,609 of the 21,600 later rows. At short gap ages the student made 49 fewer errors than persistence. By ages 4–12 it missed 36.88% of failing rows. The experiment covered disappearance of one counter while signal, PHY rate, retries, packet counts and peer identity remained available. Field recovery safety and future service-outage prediction require separate evidence.

### How the paired evaluation works

Both paths used the same 288,000 raw observations, 2,400 independent episodes, six scenarios, retry regimes, built-in weights and seed as the [fully observed rule-imitation experiment](causal-rule-student-simulation-2026-11-30.md). The SHA-256 of the ordered raw stream matched exactly. For this availability comparison every episode had a complete counter history for computing the oracle. Each episode received exactly one three-sample gap and one twelve-sample gap, beginning at ticks 24–35 and 72–83. Their order alternated by episode. The schedule was fixed before evaluation and used no measurements, future events or rule labels.

The scoring path ran production `CheckRules` on full, current observations and the maximum rate in the current eight-read window. The inference path removed the TX failure value and its presence flag **before** production feature extraction. The resulting failure-ratio feature was neutral and the required presence bit was clear. The retained head learned from 201,600 visible examples. It received zero labels and made zero weight updates during gaps. Seven consecutive visible warmup reads followed each reset or return of the counter, accounting for 50,400 rows. Every episode restarted the frozen model residual and last-known teacher. A regression test changes only hidden failure counts and verifies that the oracle can change while all three candidate predictions remain identical.

To reproduce the original compact result, run the following at revision `03e56bc`. Later evaluators also report the effect of current visible deterministic rules.

```sh
python3 tools/predict-v2-training/current_rules.py --masked-fallback > /tmp/masked-fallback.json
cmp /tmp/masked-fallback.json docs/validation/evidence/causal-rule-simulation/masked-fallback.json
```

## Source implementation after alpha.15

When only the TX-failure counter disappears, the sampler and relay status can publish `advisory_missing_counter_fallback` with the predicted class, observation count, and elapsed time since training. The learner must belong to the same station association and interface generation. The diagnostic expires after three samples or six seconds, whichever comes first. Missing peer identity, a counter reset, or stale reception suppresses it. A high QSDK inactivity counter can be contradicted by fresh RX-byte progress on the same peer. During the gap the retained weights receive no updates. This output is available for observation and does not authorize routing changes. The simulated oracle comparison above quantifies this specific missing-counter case.

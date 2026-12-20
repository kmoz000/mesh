# Current-rule imitation in 2,400 synthetic Wi-Fi episodes

The version 2 rule student agreed with the current deterministic rule on **96.23% of 133,880 eligible windows**, before updating from each window's label. The frozen network agreed on 88.70%, and repeating the preceding rule agreed on 95.76%. On degrading links, the frozen network was more accurate than the student. The target throughout was the current severity returned by production `CheckRules`. Service outages and future events were excluded from scoring.

| Predictor | Healthy errors / 115,236 | Degrading errors / 2,337 | Failing errors / 16,307 | Overall agreement | Mean class agreement |
|---|---:|---:|---:|---:|---:|
| Pre-update rule student | 2,216 | 823 | 2,006 | 96.23% | 83.52% |
| Frozen V2 network | 5,076 | 266 | 9,789 | 88.70% | 74.73% |
| Previous teacher | 2,384 | 943 | 2,348 | 95.76% | 81.06% |
| Always healthy | 0 | 2,337 | 16,307 | 86.07% | 33.33% |

The simulation generated 288,000 raw observations at two-second intervals, with 400 independent episodes each for stable links, fades, interference, congestion, abrupt loss and idle periods. Each episode started with zeroed counters, fresh model state and an empty history. The established synthetic firmware profiles omit the TX failure counter in half the episodes. Some episodes also lose the retry counter for three samples. The collector withheld 144,516 rows with missing rule inputs and 9,604 warmup rows, including fresh warmup after each gap. Exactly 1,200 episodes supplied eligible windows. Healthy, degrading and failing labels appeared in 1,200, 230 and 786 eligible episodes respectively. One episode can visit several classes. [Counts and errors by scenario and retry regime](evidence/causal-rule-simulation/result.json)

An initial coverage check showed that the original simulation did not exercise the degrading teacher class. The final experiment retained that model in half the episodes. In the other half, each frame could take up to three independent transmission attempts. For retry probability p, expected retries were p + p² and residual failure was p³. Both retry regimes used the existing simulator's RF conditions and load. All degrading labels occurred in the retry-recovery cohort. The simulator estimates packet counters from its synthetic load and a 1,200-byte packet size. The fresh evaluation seed was 260114. Student weights, learning parameters and rule thresholds were unchanged.

The evaluator uses the built-in frozen bundle, production feature extraction, the eight-sample maximum transmit rate, production `CheckRules` and `RuleStudent` from revision `0b8900c`. All four predictions refer to the same eligible row. The persistence baseline uses the frozen class for its first eligible row after reset. Only after prediction does the student receive the current label. Its residual weights updated 10,578 times, including low-margin predictions. No learned state crosses an episode or missing-counter boundary. The detector that uses deterministic rules remains authoritative.

Run from the repository root with Python 3 and Go. No device or numerical Python package is required.

```sh
python3 tools/predict-v2-training/current_rules.py --student-version 2 > /tmp/causal-rule-simulation.json
cmp /tmp/causal-rule-simulation.json docs/validation/evidence/causal-rule-simulation/result.json
```

The result includes SHA-256 hashes of the ordered raw input stream and frozen bundle. Episode and scenario labels are used for grouping. Neither the scenario label nor future events enter the network features. [Simulation driver](../../tools/predict-v2-training/current_rules.py) · [Integer scoring path](../../tools/predict-v2-training/current_rules.go)

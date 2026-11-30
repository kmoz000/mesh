# Live adaptation to deterministic rules on the T2 pair

The relay's frozen model classified a quiet link as degrading on 17 of 17 eligible samples. The local rule classified all 17 as healthy. In an initial 48-second sampling window the old student made ten bounded weight updates but continued to disagree on every sample. Its frozen logit gap exceeded what its residual could offset. The root's model already agreed with its local rule throughout the window.

The corrected student compresses large frozen logit differences to one Q8.8 unit, preserving the winning class until peer-specific evidence arrives. Bounded residuals are applied after this conversion. On another 24-sample capture from the same backhaul the relay disagreed on the first eligible sample and agreed on the following 16. The root agreed on all 17 eligible samples without changing its weights. All 34 live pre-update predictions and their cumulative counters matched an independent causal replay. The seven initial observations per endpoint warmed the telemetry window.

| Relay data | Live prior | Live disagreements | Other prior replayed on the identical inputs |
|---|---|---:|---:|
| First capture | Original | 17/17 | Scaled prior 1/17 |
| Second capture | Scaled | 1/17 | Original prior 17/17 |

The two foreground samplers observed the existing 6595 MHz backhaul. Each selected its embedded model without an external weights file. The student uses the current deterministic RF severity as its training label only after predicting. These hardware observations contained healthy teacher labels exclusively. An always-healthy classifier agrees on all of them. Future application congestion is a different outcome and remains under separate evaluation. [Original relay comparison](evidence/t2-live-rule-prior-2026-11-30/original-39-comparison.json) · [Scaled relay comparison](evidence/t2-live-rule-prior-2026-11-30/scaled-39-comparison.json) · [Scaled root comparison](evidence/t2-live-rule-prior-2026-11-30/scaled-38-comparison.json)

Fresh relay profiles set `predict_rule_student=1`; explicit off and pre-existing UCI settings remain available. The base is embedded in `cameshd`. Per-peer residuals live in RAM and reset on peer or interface generation loss. The online student publishes diagnostics while deterministic rules continue to govern actions. An archived trace retains its original student algorithm for replay.

```sh
cameshd predict-sample -learn-rules -interface "$ifname" -peer "$peer" -samples 24
d=docs/validation/evidence/t2-live-rule-prior-2026-11-30
gzip -dc "$d/scaled-39.jsonl.gz" | go run ./tools/field-v2-score \
  internal/predict/rule_student.bundle compare-rule-priors
```

## Compute cost on the physical routers

In three single-threaded native ARM64 Go benchmark runs per router, the median cost of scoring and applying the local teacher update was **4.802 µs on the root and 3.094 µs on the relay**, with zero heap allocations per operation. Prediction alone ranged from 3.062 to 7.001 µs across both routers. The benchmark used one precomputed feature vector and rotated the teacher through all three classes; timings exclude telemetry collection and feature extraction. Each physical sampling interval was two seconds. [Root timings](evidence/t2-live-rule-prior-2026-11-30/benchmark-38.txt) · [Relay timings](evidence/t2-live-rule-prior-2026-11-30/benchmark-39.txt)

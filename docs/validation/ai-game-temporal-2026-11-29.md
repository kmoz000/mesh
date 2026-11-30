# Compact temporal RF alarm: synthetic holdout result

The original alarm loop suppressed alarms using the outage label. The [corrected replay](../../tools/ai-game/README.md#outcome-blind-replay-of-the-frozen-alarms) reports new results for the frozen models.

This is an offline simulation result, not T2 field accuracy. Two deterministic
216,000-row worlds were generated at two-second cadence. Training used 151,200
rows from seed `20261129`; threshold selection used its separate 43,200
development rows. The model, threshold, code, and alarm policy were frozen in
commit `e1347b1` before generation or evaluation of seed `20261204`. Only
21,600 test rows from that fresh world were scored. The compressed worlds are
reproducibly generated and intentionally not committed.

The candidate is a 12-feature weighted logistic model with current RSSI, EMA,
3/6/10-tick EMA declines, retry/failure fractions, PHY fraction, busy/noise,
inactivity, and duration availability. It uses only current or past samples.
Its 148 float32 parameter bytes include preprocessing, weights, and bias.
Host NumPy batch scoring took 41.63 ns per row in this run; this is **not** an
embedded inference benchmark. The research feature schema has 20 inputs and
is not the 27-channel V2 runtime schema or a loadable wmeshd model bundle.

The predeclared synthetic gate required at least 50% recall on fading
incidents, at most five false alarms per simulated router-day, and at least
two seconds median lead. An incident starts after 30 clean seconds since the
previous outage; an alarm requires two positive ticks, has a 30-second
cooldown, and must arrive within 30 seconds before the incident. The
deterministic comparison uses the already frozen EMA rule (lag 3, drop 0.09,
RSSI ceiling 0.35) under the same evaluator. It is a research proxy, not a
field replay of Go `CheckRules`.

| Metric | Temporal model | Frozen deterministic rule |
| --- | ---: | ---: |
| Development fading incidents warned | 1/25 (4%) | 9/25 (36%) |
| Development false alarms / simulated router-day | 0 | 4.16 |
| Fresh fading incidents warned | 0/15 (0%) | 3/15 (20%) |
| Fresh all outage incidents warned | 0/35 (0%) | 3/35 (8.57%) |
| Fresh abrupt-loss incidents warned | 0/20 | 0/20 |
| Fresh false alarms / simulated router-day | 0 | 0 |
| Fresh median lead | unavailable | 6 s |

**The temporal candidate failed and is rejected.** The deterministic rule
also missed the ≥50% fading recall target on the fresh world. No predictor
changes or device deployment follow from this experiment. Abrupt loss has
no precursor in this generator. Future work needs independent, labelled
device captures, a time/device holdout, and shadow evaluation; the invented
RF and packet-delivery formulas cannot establish field performance.

The [frozen model](evidence/ai-game/temporal-model.json) and
[machine-readable report](evidence/ai-game/temporal-report.json) preserve the
exact configuration and metrics. Development world SHA-256:
`29ef7f63a7dea195e8382c7fd5b17d6da2bd6fb806ce36f5e4e78647bd2f6932`.
Fresh world SHA-256:
`f5fb7209f3b6703f69bd27707dcfc85048ac32aec2d405d9a2f947ef9ee78dc0`.

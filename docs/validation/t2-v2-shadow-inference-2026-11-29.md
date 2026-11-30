# V2 shadow inference gate — 29 November 2026

The agent now decodes a schema-verified V2 bundle and runs its 27→16→8→3
integer network only to annotate the opt-in `WMESH_PREDICT_V2_SHADOW=1` trace.
Trace version 3 carries the feature schema hash, model payload SHA-256, ten
feature-presence bits, sequence, raw logits and proposed class. A score is
absent until eight consecutive same-generation observations are available;
the trace records `no_v2_model` or `window_not_ready` instead of inventing a
class. The V2 output has no route to live link flags, parent selection,
roaming or repair. A test model that proposes failure on every sample leaves
the deterministic live flags healthy.

`go run ./tools/predict-v2-shadow-sim` replays 100 synthetic quiet episodes
and 100 synthetic fades through the actual V2 extractor and integer scorer.
It uses a hand-built threshold fixture, seed 913 and 16 two-second ticks per
episode. The [reproducible report](evidence/predict-v2-shadow-sim/report.json)
has SHA-256
`8b780d47c245f0bb27177b5667ce09cf6d2afb3313df30da0bdb4fa2eab65f0b`.
It records 0/100 quiet-episode alarms, 53/100 fade episodes with a two-sample
warning 2–10 seconds before the synthetic outage, 1,800 scored samples and
missing duration/survey in all 3,200 generated samples. Those numbers check
the wiring and missing-feature handling. They are **not field recall, field
false-alarm rate or calibrated model performance**.

The existing [one-hour field capture](t2-field-hour-2026-11-29.md) and
[brief loaded capture](t2-ai-brief-live-2026-11-29.md) contain only negative
source-bound traffic labels and no V2 model trace. The brief load had 30/30
valid V2 feature rows and all duration/survey inputs missing; no qualified V2
weights were installed. Therefore the V2 **field accuracy gate remains open**.

The exact remaining gate is a frozen, schema-hashed V2 candidate trained on
device/time-separated, independently labeled field histories that include
natural positive incidents and quiet negatives across multiple radios and
sites. On the target firmware, run opt-in shadow scoring with a same-boot,
source- and device-bound traffic probe, raw status capture, preserved model
bundle hash, and complete trace. Predeclare the score threshold, two-sample
hysteresis, cooldown and incident matching rule. Report event recall, lead
time, calibration and false alarms per router-day on a held-out device/time
slice, with duration/survey missingness and dropped trace rows disclosed.
Only after that can a separately guarded action trial be considered.

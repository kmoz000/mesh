# Synthetic RF prediction game

`simulate.py` generates deterministic, labelled 2-second RF episodes with
Wi-Fi 6/7, 20–320 MHz, one to four spatial streams, optional MLO, and a
firmware profile without TX/RX duration counters. It includes stable links,
fades, interference, congestion, abrupt loss, and idle traffic. Features use
only current and earlier samples; the label marks a simulated packet outage
within the next ten seconds. A qualifying outage spans at least two probes.
Whole episodes, including all six causes, are
assigned to train, development and held-out test splits.

```sh
python3 tools/ai-game/simulate.py --episodes 1200 --ticks 180 \
  --seed 20261129 --output /tmp/wmesh-ai-game.jsonl.gz
python3 tools/ai-game/simulate.py --episodes 1200 --ticks 180 \
  --seed 20261201 --output /tmp/wmesh-ai-game-sealed.jsonl.gz
python3 -m pip install numpy==2.2.6
OPENBLAS_NUM_THREADS=1 python3 tools/ai-game/train.py \
  --data /tmp/wmesh-ai-game.jsonl.gz \
  --sealed-test /tmp/wmesh-ai-game-sealed.jsonl.gz \
  --report /tmp/wmesh-ai-game-report.json \
  --model /tmp/wmesh-ai-game-research-model.json
```

The offline trainer fits a 20→16→8→1 MLP. It chooses an alarm threshold on
the development episodes under a predeclared synthetic five false alarms per
router-day budget. It then reports alarm precision, incident recall, false
alarms per simulated router-day and lead time on episodes from a separate,
unseen world seed. The report includes the full threshold curve; the selected
threshold comes only from the development set. The other predeclared synthetic
bounds are at least 50% recall on predictable fading incidents and at least
two seconds median lead time. A failure is reported as a failure. The report
also includes a fixed six-rule proxy baseline on the same sealed episodes;
it maps current `CheckRules` thresholds to synthetic feature units and is
not a replay of Go rules against real counters. Two consecutive positive
samples and a 30-second cooldown are part of the alarm rule; alarms up to
30 seconds before an outage count as early warnings. Outage flaps closer
than 30 seconds count as one incident. The JSON model
is marked `research_only`; `wmeshd` cannot load it as a v1 902-byte bundle.
Its SHA-256 descriptor identifies the 20-feature research schema. Current
on-device v1 extraction and weights remain unchanged.

This is a software stress game. The feature and traffic formulas are invented
for repeatable edge cases, so a favorable score cannot qualify the model on
T2 radios. Live relay samples currently lack both duration counters; an
actual v2 runtime schema needs field labels, an independently frozen
device/time holdout, calibration, and a separately versioned bundle before
the model can affect any parent or health decision. Abrupt unannounced loss
has no precursor and should not be expected to be predicted perfectly.

## Compact temporal candidate (rejected)

`temporal.py` trains a 12-input logistic alarm from current and earlier
synthetic samples. It uses the 20-feature **research** schema, which differs
from `internal/predict`'s 27-channel V2 runtime schema. The frozen research
model is not a `wmeshd` bundle. The 148 float32 parameter bytes count twelve
means, twelve scales, twelve weights, and one bias; JSON metadata is larger.

The fit command reads only the development world. Its output was committed as
`e1347b1` before seed `20261204` was generated. The separate evaluate command
reads the frozen model and the fresh world without retraining or changing the
threshold. Reproduce with Python 3.14 and NumPy 2.5.5:

```sh
python3.14 -m venv /tmp/wmesh-ai-venv
/tmp/wmesh-ai-venv/bin/pip install numpy==2.5.5
/tmp/wmesh-ai-venv/bin/python tools/ai-game/simulate.py --episodes 1200 --ticks 180 --seed 20261129 --output /tmp/wmesh-temporal-dev.jsonl.gz
OPENBLAS_NUM_THREADS=1 /tmp/wmesh-ai-venv/bin/python tools/ai-game/temporal.py fit --data /tmp/wmesh-temporal-dev.jsonl.gz --model /tmp/wmesh-temporal-model.json
/tmp/wmesh-ai-venv/bin/python tools/ai-game/simulate.py --episodes 1200 --ticks 180 --seed 20261204 --output /tmp/wmesh-temporal-sealed.jsonl.gz
OPENBLAS_NUM_THREADS=1 /tmp/wmesh-ai-venv/bin/python tools/ai-game/temporal.py evaluate --model /tmp/wmesh-temporal-model.json --sealed-test /tmp/wmesh-temporal-sealed.jsonl.gz --report /tmp/wmesh-temporal-report.json
```

The [report](../../docs/validation/ai-game-temporal-2026-11-29.md) records a
failed synthetic gate. Neither model nor threshold is enabled on a router.

## Bounded research refinement

`refine.py` searches a fixed grid of deterministic EMA-decline alarms using
only development episodes. A new incident requires 30 seconds without an
outage since the previous one; this avoids counting continued flaps of one
degraded link as multiple recoveries. The selected rule was committed before
the fresh-seed world was generated. Reproduce the follow-up with:

```sh
python3 tools/ai-game/simulate.py --episodes 1200 --ticks 180 \
  --seed 20261203 --output /tmp/wmesh-ai-game-fresh-20261203.jsonl.gz
OPENBLAS_NUM_THREADS=1 python3 tools/ai-game/refine.py \
  --data /tmp/wmesh-ai-game.jsonl.gz \
  --sealed-test /tmp/wmesh-ai-game-fresh-20261203.jsonl.gz \
  --report /tmp/wmesh-ai-game-refined-report.json
```

The [follow-up report](../../docs/validation/ai-game-refined-2026-11-29.md)
records a failed synthetic acceptance result. This remains an offline game;
the rule has not been added to the controller or tested against field labels.

## Outcome-blind replay of the frozen alarms

Older research runs consulted the outage label while deciding whether to emit
an alarm. The current game emits alarms from scores, cooldown and optional RSSI
rearm alone. It then compares their timestamps with the delivery record.
An alarm during an outage counts as late and consumes the cooldown. Earlier
reports preserve their original evaluator and seeds.

A fresh replay used 216,000 samples across 1,200 episodes from seed 492051.
The frozen temporal model warned before 1/130 fading incidents with zero
false and zero late alarms. The frozen deterministic rule warned before
30/130 with 19 false and 17 late alarms. Its median warning was eight seconds.
The original MLP warned before 49/301 fading onsets with 35 false alarms. Its
original event definition groups flaps by time since the last counted onset.
The other two group flaps by time since the last outage sample. None warned
before any of the 200 abrupt incidents. All three missed the 50% fading
recall target. These models use the 20-feature research schema.

Reproduce the [full result](../../docs/validation/evidence/ai-game/causal-frozen.json)
from the repository root with NumPy installed.

```sh
python3 tools/ai-game/replay_frozen.py --seed 492051 --artifacts docs/validation/evidence/ai-game
```

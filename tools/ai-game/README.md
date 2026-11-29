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

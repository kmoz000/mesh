# Synthetic warning accuracy under a shared alert budget

**Retain the existing frozen model in shadow mode.** A fresh training run tested whether dropping targets that require predicting an abrupt disconnect before any observable change would improve warning accuracy. On the sealed synthetic comparison, the new model warned before 7 of 113 fading outages. The existing frozen model warned before 8 and raised one fewer false alert. Both missed all 50 abrupt onsets, for which the generator supplies no precursor. The difference of one fading event offers little evidence about the relative accuracy of the networks.

## Sealed results

The common population contained 300 entire simulated single-link histories, 33,900 ready windows and 61,368 seconds of healthy alert exposure. Both networks and the production deterministic teacher had the input counters they require in these histories. All three used two consecutive positive ticks and a 30-second cooldown. An early hit required a warning two to ten seconds before a distinct simulated outage onset.

| Operating point | Fading outages warned | False alerts | False alerts / simulated router-day | Late alerts | Median lead on hits |
| --- | ---: | ---: | ---: | ---: | ---: |
| Frozen model, calibrated | 8/113 (7.1%) | 1 | 1.41 | 39 | 2 s |
| Newly trained model, calibrated | 7/113 (6.2%) | 2 | 2.82 | 37 | 2 s |
| Deterministic teacher, budget-constrained | 0/113 | 0 | 0 | 0 | — |
| Frozen model, native class 2 | 23/113 (20.4%) | 16 | 22.53 | 66 | 4 s |
| Newly trained model, native class 2 | 28/113 (24.8%) | 15 | 21.12 | 64 | 6 s |
| Deterministic teacher, native failing severity | 16/113 (14.2%) | 253 | 356.20 | 124 | 6 s |

The deterministic teacher assesses current link health. Treating each sustained failing verdict as a forecast of a future outage produces the high false-alert count above. Neither enabled severity cutoff met the development budget of five false alarms per simulated router-day. The constrained teacher therefore abstained throughout. The native teacher row shows the tradeoff at its actual failing severity. This experiment made no change to runtime rules or alarm thresholds.

The full holdout also included 300 episodes in which the simulated firmware omitted TX failures. Those episodes supported V2 inference, while the live deterministic teacher would lack a required counter. Across all 600 histories, the calibrated frozen model warned before 12/218 fading onsets with 2.11 false alerts/day. The calibrated candidate warned before 9/218 with 2.81 false alerts/day. Neither warned before any of the 100 abrupt onsets. Both fell short of the existing 50% fading-recall target. [Full counts by scenario and operating point](evidence/v2-precursor/synthetic-result.json)

## Training and validation

Two independent seeds, 392731 and 514819, supplied 1,200 synthetic histories of 120 ticks each, or 144,000 raw observations. The experiment removed 1,000 healthy training rows whose future-outage label preceded an externally imposed abrupt loss. The existing trainer then fit the same 27→16→8→3 network for 20 epochs using 121,784 eligible rows across three classes. Training used synthetic data exclusively. The candidate differed from the original model in training seeds, dataset size and target selection, so this comparison cannot isolate the effect of removing abrupt targets.

Development seed 675239 supplied a separate 600 histories. Each method selected its operating point from a fixed grid, maximizing fading hits under the same budget on the 300 histories with complete teacher inputs, breaking ties by fewer false alarms, then the lower threshold. Both networks selected a raw integer class-2 logit margin of 512. The candidate weights, code, development results and operating points were committed at `0d0c66a` before evaluating sealed seed 846091 once. Each seed generated fresh link trajectories, traffic outcomes and equipment capabilities from the same simulator family. The simulated environment has no multi-hop topology, novel hardware site or measured roaming path. Previous field data never entered fitting, calibration or synthetic scoring. [Frozen operating points and artifact hashes](evidence/v2-precursor/operating-points.json) · [Independent hardware audit](t2-frozen-field-gate-2026-11-29.md)

To reproduce in an empty directory with Python and NumPy 2.5.5, run from the repository root.

```sh
RUN=$(mktemp -d)
export OPENBLAS_NUM_THREADS=1 VECLIB_MAXIMUM_THREADS=1
go build -o "$RUN/score" ./tools/predict-v2-training
python3 tools/predict-v2-training/precursor_fit.py "$RUN/score" "$RUN"
FROZEN="$PWD/docs/validation/evidence/v2-trained/synthetic.bundle"
python3 tools/predict-v2-training/precursor_compare.py calibrate "$RUN/score" "$FROZEN" "$RUN"
python3 tools/predict-v2-training/precursor_compare.py evaluate "$RUN/score" "$FROZEN" "$RUN"
cmp "$RUN/synthetic-result.json" docs/validation/evidence/v2-precursor/synthetic-result.json
```

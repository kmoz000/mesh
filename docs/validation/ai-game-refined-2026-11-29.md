# Bounded synthetic RF alarm refinement, 29 November 2026

The original alarm loop suppressed alarms using the outage label. The [corrected replay](../../tools/ai-game/README.md#outcome-blind-replay-of-the-frozen-alarms) reports new results for the frozen models.

This is a second **synthetic-only** experiment. The [original result](ai-game-2026-11-29.md)
remains unchanged and failed acceptance. No research alarm or model was enabled
on T2 devices.

The first evaluator counted some repeated outage flaps during a continuous fade
as separate incidents. This refinement counts a new incident only after 30
clean seconds since the previous outage tick. It scores one alarm only if two
consecutive samples satisfy a falling 3-to-8-tick EMA trend and current RSSI
ceiling. Alarms have a 30-second cooldown and require 15 healthy RSSI samples
before rearming. The warning window is 30 seconds. These rules and a fixed
225-candidate search grid were [committed as `dcae75a`](../../tools/ai-game/refine.py)
before the fresh world was generated or evaluated.

The development world is seed `20261129`; the fresh sealed world is seed
`20261203`. Both contain 216,000 two-second samples. The search used only the
43,200 development samples from the first world. Exactly 21,600 test samples
from the fresh world were opened once after selection. The deterministic
alarm uses normalized EMA and RSSI values from the research v2 schema. It is
not a device-ready controller change.

| Development frontier (25 fading incidents) | Fade recall | False alarms / simulated router-day | Median lead |
| --- | ---: | ---: | ---: |
| Best within the predeclared ≤5 alarm budget: lag 3, drop ≥0.09, RSSI ≤0.35 | 9/25 (36%) | 4.16 (4 alarms) | 8 s |
| Least noisy candidate with ≥50% fade recall: lag 3, drop ≥0.08, RSSI ≤0.35 | 13/25 (52%) | 6.24 (6 alarms) | 6 s |
| Highest fade recall in the fixed grid | 18/25 (72%) | 11.44 (11 alarms) | 10 s |

**None of the 225 development candidates met both the ≤5 false alarm budget
and ≥50% fade recall target.** The selected within-budget candidate was frozen
before the fresh test. Its sealed result was:

| Fresh sealed synthetic result | Value |
| --- | ---: |
| Fading incidents predicted | 4/13 (30.77%) |
| All outage incidents predicted | 4/33 (12.12%) |
| Abrupt-loss incidents predicted | 0/20 |
| False alarms / simulated router-day | 10.42 (5 alarms) |
| Alarm precision | 44.44% |
| Median lead | 8 s |

**Synthetic acceptance failed** on recall and false alarm rate. The four
fading alarms and five false alarms occurred in the fade scenario; the other
causes generated no alarm. The rule cannot predict abrupt loss without a
precursor. The game has invented RF and packet delivery formulas, so even a
passing synthetic result would not qualify field accuracy. A production path
still requires labelled T2 failures, a device/time holdout, calibration,
and shadow evaluation before any decision integration.

Reproduce with [the documented commands](../../tools/ai-game/README.md).
The complete fixed-grid development curve and sealed metrics are in the
[JSON report](evidence/ai-game/refined-report.json). Compressed worlds are in
ignored local `build/ai-game/` directories; generation is deterministic.

| Artifact | SHA-256 |
| --- | --- |
| Development world | `bef8773b71e8b764f7da2bdfd9bd63041f2cd78b6e19d45ee289b590c83ef1af` |
| Fresh sealed world | `7641c1a294ca7131d41ec7ac93170a4430a3dfcad8712e638f56b9e6ed713e4b` |
| [Refinement report](evidence/ai-game/refined-report.json) | `28982e275345de851ca5e31e116a001e33fc18ee86e43bf48d1e0193c6cf0632` |

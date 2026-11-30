# Prospective third T2 native-demand cohort

The third, separately guarded physical 5745 MHz/80 MHz, native 30 Mbps T2 session used the [evaluation plan](t2-native-demand-third-session-plan-2026-11-30.md) committed as `e30455d` before outcomes and the [operator's phase schedule](evidence/t2-native-demand-rc-cohort-2026-11-30/protocol.md) committed as `a84d3b5` before acquisition. The raw operator capture is commit `7e5cc2a`. This evaluation used the frozen four-feature model and thresholds without refitting or schedule-derived labels. The cohort is a third session on the same hardware pair, not a new deployment population.

The [capture gate receipt](evidence/t2-native-demand-rc-independent-score-2026-11-30/capability.json) passed: AP `caplpoaimel1` ifindex 271, peer `06:03:7f:12:46:46`, 76 RF rows, 75 genuine bidirectional native byte intervals, 69 warmed model rows and 1,500 exact, source-bound 1 KiB echo attempts on the same boot clock. Sixty-three warmed rows had a complete observed 12 s service future. The decompressed RF/service SHA256s are `4c0542ed7411008c0171a1aeefbe910dc03ea5b738c98455678c98c0e77bd84f` and `c9154adb035d776b62c50f4f9d76976f926fc063c77fa565b054053c50157013`. The compressed raw files are SHA256 `6c97da688f7f54ddb8edbb138eca32797f7feb6af89a3373910479f91d9026f7` and `a92080419400896f0708331340963e9ea0fc43ef41a8706b26f6f6253b56ae36` respectively.

Independent echo outcomes yielded **3 eligible congestion episodes** and one separate run of three consecutive failed echoes. Of 1,500 attempts, 1,417 completed a full echo; 194 completed echoes took >10 ms. No service schedule was >20 ms late. The oracle assigned 12 positive, 29 quiet, and 28 censored RF windows. Offered-load markers were not used for labeling. The separate link-health rules reported zero triggered flags and zero severity in all 69 warmed RF rows. The service probes detected congestion while those RF rules continued to classify the link as healthy.

| Frozen predictor | Episodes warned | Positive windows warned | False warnings / complete quiet windows | Lead before warned episodes |
| --- | ---: | ---: | ---: | --- |
| Four-feature native logistic | 2/3 | 4/12 | 6/29 | 5.52 s, 5.12 s |
| Deterministic native total-rate rule | 2/3 | 3/12 | 2/29 | 5.52 s, 3.12 s |
| Existing seven-feature advisory | 0/3 | 0/12 | 0/29 | none |
| Earlier quantized head | 2/3 | 4/12 | 9/29 | 5.52 s, 5.12 s |

The native logistic missed the middle eligible congestion episode and raised more quiet-window warnings than the frozen total-rate rule. Thus this new session does **not** show an advantage over that deterministic baseline. Quiet windows overlap at 2 s cadence, so 6/29 and 2/29 are the direct false-warning denominators; the observations do not establish a field-wide false-alarm frequency. The single three-failure outage is reported separately and does not add an eligible warning episode by itself.

The released in-device native advisory matched the frozen Python model on **69/69** warmed rows: zero warning or presence mismatches and maximum absolute score difference `8.881784197001252e-16`. Its emitted model SHA256 matched `6223446d16e0c5e318e88d7e91befb0e61d2c9cad4b848cf1fc095195b3f6c6e`; the emitted profile said `matched_local_scheduler_profile_shadow`.

The [oracle](evidence/t2-native-demand-rc-independent-score-2026-11-30/oracle.json) and [score](evidence/t2-native-demand-rc-independent-score-2026-11-30/result.json) retain every row, event and censor. Reproduce from the raw operator archive with `evaluate.py --outcome congestion --role holdout --provenance controlled --service-interface caplpoaimel1 --source 198.18.88.1 --destination 198.18.88.2:5206`, then `native_demand.py score --model internal/predict/native_demand_v1.json`. Evaluator and model source hashes are in the preregistered plan. No router changes were made for this evaluation.

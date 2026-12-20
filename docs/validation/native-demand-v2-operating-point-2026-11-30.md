# Conservative native-demand operating point

The production native-demand advisory now uses `native_demand_v2.json`. Its four directional native-byte features, coefficients, intercept, and deterministic total-rate comparator are identical to v1. Only the neural warning threshold changed from 0.19220060902513203 to **1.0**. V1 and its frozen field artifacts remain intact.

The threshold selection reads **only the original development set**: the maximum complete quiet-window logit is 0.9188127044391753, and the next whole-number logit is 1.0. That operating point retains warnings before all three development episodes and issues zero warnings in its 23 complete quiet windows. The replay script verifies this arithmetic, source hashes, distinct development and holdout data, and the unchanged frozen weights before scoring the later sessions. No service outcome or offered-load marker enters on-device inference.

| Session | V1 neural episodes / quiet warnings | V2 neural episodes / quiet warnings | Frozen total-rate episodes / quiet warnings |
| --- | --- | --- | --- |
| Development | 3/3; 2/23 | 3/3; 0/23 | 3/3; 1/23 |
| First physical holdout | 2/3; 4/32 | 2/3; 2/32 | 1/3; 7/32 |
| Later RC physical cohort | 2/3; 6/29 | 2/3; 2/29 | 2/3; 2/29 |

V2 retains the previously observed 2/3 episode recall in each later session, reduces quiet-window warnings, and is no worse than the deterministic comparator on those two counts. It loses some early warning time: the latest correctly warned episode is now warned 3.12 s before onset instead of 5.12 s in the RC cohort; all counted leads remain within the original 2–10 s acceptance window. One episode in each later session remains missed. These are overlapping 2 s forecast windows on the **same T2 pair and 5745 MHz/80 MHz/30 Mbit/s scheduler profile**, so the observed quiet-window fractions do not estimate a deployment-wide false-alarm rate.

This is a retrospective operating-point change made after both holdout results were visible. The threshold calculation itself uses no holdout labels, and the chronological replay keeps the later raw captures out of fitting. A new prospective cohort is needed to establish how the revised warning behaves in fresh traffic. It remains an opt-in shadow advisory and does not actuate routing or radio settings.

[Replay result](evidence/native-demand-v2-replay-2026-11-30/result.json) · [Replay program](../../tools/field-service-eval/evaluate_native_v2.py) · [V2 model](../../internal/predict/native_demand_v2.json)

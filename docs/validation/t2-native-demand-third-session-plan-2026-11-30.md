# Frozen evaluation plan: third physical 5 GHz native-demand session

Frozen **before** receiving the new cohort's service outcomes. The operators own the guarded 5745 MHz/80 MHz WPA3 AP/STA fixture at the existing native 30 Mbps limit and will preregister the workload phase schedule separately before load. This evaluator performs no router actions.

## Inputs and identity

- AP-side `predict-sample` raw JSONL at 2 s cadence with exact boot ID, AP interface/ifindex, PHY index, peer MAC and native per-peer TX **and** RX byte counter, width, delta, interval and rate. The AP preflight must show AP type, same peer, 5745/80 and effective 30 Mbps. No negotiated PHY-rate substitution.
- Independent AP-side, source-bound 1 KiB TCP echo attempts every 100 ms, 80 ms deadline, including misses. Each row carries the same boot ID, monotonic uptime/error, scheduling lateness, exact source/interface/destination and unique sequence.
- The operators preserve the predeclared phase schedule, uptime/UTC anchor, workload receipts and actual fixture stop marker. The stop marker, if earlier than service capture end, censors all later attempts. An association, interface generation or counter-direction gap resets model history.
- `native_capture_gate.py` must pass before scoring. No outcomes are used to repair a missing input.

## Frozen outcome and comparisons

Run `evaluate.py` with `--outcome congestion --role holdout --provenance controlled`. Independent congestion onset is at least three RTTs above 10 ms or failed exact echoes in ten consecutive qualified attempts; ten seconds of observed quiet rearm. A forecast is eligible only 2–10 s before an observed onset. A negative window needs a complete healthy 12 s future. Late service schedules (>20 ms), clock error (>10 ms), identity breaks and incomplete futures are censored. Separate three-consecutive-failure outages are recorded, not silently merged with congestion. Report positive/quiet/censored windows, eligible/warned episodes, lead time per warned episode, false warnings per quiet window and observed hour, and all service outages.

Compare the frozen four-feature native logistic head with the frozen deterministic total native-rate threshold in the same model, plus the previously existing seven-feature advisory when present. No coefficient, threshold, feature or phase adjustment after outcomes. The logistic threshold is `0.19220060902513203`; the native total-rate rule is `9.122433116827096 Mbps`. The frozen model `internal/predict/native_demand_v1.json` SHA256 is `6223446d16e0c5e318e88d7e91befb0e61d2c9cad4b848cf1fc095195b3f6c6e`; prior rule-student bundle SHA256 is `7c39c50f96254c9d0a80261172634cf07d15a0158dcfb5ee06aa19c8b876eff4`. Evaluator source SHA256s: `native_demand.py` `5d5fc4b7718a700677c43c25b5f4f2816dc841ecaa51da490c6937171cc2644a`, `evaluate.py` `b62304a6089a1d29983a2c9187fab5dfa732ba8e29951e5cf1944b97b321934f` at source commit `2eb3eaff40d2ec1b392bbdcc56dfe3cc5cb0ba85`.

If the capture gate fails, report exact missing capability and count no predictions. If no qualifying onset occurs, report zero eligible episodes and the quiet-window false-warning rate without claiming recall. The new session is a physical cohort on the same T2 pair, not independent hardware deployment.

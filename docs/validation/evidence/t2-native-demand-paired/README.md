# Paired congestion forecasts on three T2 test sessions

Across three controlled 5 GHz sessions on the same T2 pair, the frozen V2
congestion advisory warned 2–10 seconds before six of nine eligible episodes.
The deterministic total-rate rule warned before four. Four episodes had
warnings from both, two from V2 alone, and three from neither. On the
prospective V2 session, V2 caught one additional episode and issued one
additional quiet-window warning. [Prospective protocol](../../native-demand-v2-prospective-protocol-2026-11-30.md)

| Test session | V2 episodes warned | Rule episodes warned | V2 quiet-window warnings | Rule quiet-window warnings |
| --- | ---: | ---: | ---: | ---: |
| First historical replay | 2/3 | 1/3 | 2/32 | 7/32 |
| Later historical replay | 2/3 | 2/3 | 2/29 | 2/29 |
| Prospective V2 session | 2/3 | 1/3 | 2/27 | 1/27 |
| Combined | 6/9 | 4/9 | 6/88 | 10/88 |

Each session contained 1,500 independent TCP echo attempts over 150 seconds.
The comparison verifies the development RF and echo hashes against the frozen
model, verifies that the full development and test capture intervals are
disjoint on the recorded kernel boot, and regenerates every scored forecast
label from the raw echo log. Both predictors use the same warmed RF
observations. Every eligible onset is counted once within its session,
regardless of the number of preceding warnings. [Machine-readable comparisons and input hashes](result.json)

Only the last session was prospectively frozen for V2. The quiet observation
windows overlap, and all nine eligible congestion episodes arose under
controlled traffic on one pair. Natural outage prediction, independent-site
accuracy and a population false-alarm rate remain unmeasured.

Reproduce from the repository root with
`python3 tools/field-service-eval/paired_native_holdouts.py`.

# V2 field capture replay

This read-only tool converts `field-ai-capture` status JSONL to the production
`predict.ExtractV2` Q8.8 shadow feature vector. It streams one output JSON row
per observed link and prints a JSON integrity report to stdout.

```sh
go run ./tools/predict-v2-replay \
  -input build/field-captures/2026-11-29/relay.jsonl \
  -output build/field-replay/relay-features.jsonl > build/field-replay/report.json
```

The report includes the input SHA-256 and V2 schema hash. The tool checks
capture sequence, agent identity and boot, monotonic uptime, link identity,
counter width, rate precision, and counter resets. It restarts a link window
after a reset or a gap over 10 seconds. A boot or sequence discontinuity fails
the replay, because crossing it would make derived deltas ambiguous.

The older November 2026 relay capture does not include rate or counter
availability flags. Positive cumulative values are marked **inferred present**;
zero values are **unknown**, not asserted as measured zero. The JSON report
counts each inference and unknown by counter in this order: TX packets, TX
retries, TX failed, TX bytes, RX bytes. Missing TX/RX durations and unmatched
surveys remain absent in the feature mask and their value channels are neutral.
These conservative choices prevent the replay from silently inventing missing
measurements. This data has no positive link-failure labels, so the output is
feature and integrity evidence only, not model accuracy or recovery proof.

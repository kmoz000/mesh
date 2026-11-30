# Field AI negative-condition replay — 29 November 2026

The [replay tool](../../tools/analysis/field-ai-negative-replay.py) joins the
one-hour relay field capture to its source-bound 100 ms probe on the same boot.
It also joins the valid traffic-only [A/B/A campaign](../../raw/t2-capability-queue-20261129T165328Z/)
to each router's own 100 ms direct-radio and overlay probes. The command is:

```sh
python3 tools/analysis/field-ai-negative-replay.py \
  --capture build/field-captures/2026-11-29/relay.jsonl \
  --hour-probe build/field-captures/2026-11-29/relay-probe.json \
  --aba raw/t2-capability-queue-20261129T165328Z \
  --labels-output /tmp/aba-negative-labels.jsonl > /tmp/field-ai-negative-report.json
```

The one-hour capture/probe SHA-256 values are
`34bca748608dfffdcb3541d963a1f7ccb8dee14eab0d46e90b1835c228cf8366`
and `e623105d461fcc7e74debfc35026f7cd9f8e73ea50acb66a0b0a9a623b7c7de9`.
The original probe binds its source address but has no device field. Its
same-boot, valid, reply-complete trace yields **1,793 negative precursor rows**
under the existing 2–10 second label rule. The captured live daemon had
**0 anomaly and 0 degrading flags** on those rows. All 1,800 status samples
lacked duration counters and none had complete V1 neural-model input. There
were no natural positive labels, so recall and model accuracy are unmeasured.

For the A/B/A campaign, exact source, target, device, boot, sequence, timing
and reply checks pass on all four probes. A host `iw` sample is retained as
negative only when both local probes surround it by at least 350 ms with at
least eight replies in a one-second envelope. Phase assignment uses the host
sample's second-resolution UTC and excludes one second at either phase edge.
This yields **571 root and 572 relay probe-aligned negative RF snapshots**, of
which **225 root and 224 relay** are under the nine 15-second load phases.
Their per-sample labels and missing-field maps are in
[`aba-negative-labels.jsonl`](evidence/field-ai-negative-replay/aba-negative-labels.jsonl);
the [machine report](evidence/field-ai-negative-replay/report.json) records
source hashes and phase counts.

The relay `iw link` samples expose signal, PHY rates, packet counts and bytes,
but no TX retries, TX failures, inactive time, duration or survey. The root AP
`iw station` samples expose those counters except duration and survey. A
counterfactual replay of the published deterministic thresholds on root AP
snapshots fires the **silence** rule in **216/216** eligible under-load pairs:
the AP's `inactive time` stayed at 300,000 ms while both paths delivered every
probe. This is an AP-driver measurement artifact, not observed relay daemon
false alarms. Root is the controller role, and those AP counters are not its
live relay predictor inputs.

The A/B/A run did not capture concurrent relay agent status or a V2 shadow
trace. Thus its **live deterministic and V2 classifier false-alarm rates are
unmeasurable**. The older one-hour trace predates the 27-channel V2 schema.
There is no qualified V2 classifier to score. Zero packet loss gives negative
conditions only; it cannot establish positive recall, calibration, recovery,
roaming or throughput caused by AI.

Future traffic-only A/B/A runs can set `WMESH_FIELD_CAPTURE_SHA256` to the
SHA-256 of a pre-staged `/tmp/field-ai-capture` binary. The runner then starts
one bounded, read-only relay capture at 2-second cadence, checks its complete
line count, and preserves it beside the probes. No daemon restart or model
enable is involved. This supplies the missing concurrent agent-status cadence
for V2 feature replay; an actual V2 false-alarm estimate still requires a
frozen classifier and a qualified holdout.

# Read-only field AI data collection

The current v1 model is disabled on T2 because TX/RX duration counters were
absent in 900/900 captured station samples. A synthetic game cannot replace
field labels. This tool collects the existing agent status contract every two
seconds without enabling a model, changing a radio or storing credentials.
The status now exposes availability flags for each essential counter and raw
TX/RX duration values only when the driver provides them. The output is a
bounded 0600 JSONL file with kernel boot uptime, agent boot, node ID, exact
status snapshot and SHA-256. New captures bracket each status read with
`/proc/uptime` and record `captured_uptime_error_ms`, so event joins can
account for clock quantization and read delay. Missing/stale status produces
an explicit gap.

Build for the device and run alongside the same-device traffic probe:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags='-s -w' \
  -o field-ai-capture ./tools/field-ai-capture
./field-ai-capture -status /tmp/wmesh-status.json -interval 2s \
  -duration 1h -max-bytes 67108864 -output /tmp/field-status.jsonl
# Run t2-probe concurrently, source-bound from this router to an external endpoint.
python3 tools/field-ai-capture/audit.py /tmp/field-status.jsonl \
  --probe /tmp/field-traffic-probe.json \
  --labels-output /tmp/field-traffic-labels.jsonl
```

The auditor requires the same kernel boot and valid probe scheduling. Three
consecutive unanswered probes define a **traffic outage**; a status sample is
labelled positive only when such an outage starts 2–10 seconds later. Samples
near an outage or without 12 seconds of future probe coverage are excluded.
The lead-time clock uses the status snapshot's measured age, not just the
collector's read time; new uptime error bounds further censor ambiguous
window boundaries.
Only one observed peer can receive a link label; multi-link or ambiguous
observations are excluded. The label is path loss, not proof of an RF cause.
When positive rows exist, exporting labels requires
`--natural-observation-attested` to affirm that no deliberate fault was
injected during the capture; a plain audit report remains available without
that assertion. The assertion does not establish model accuracy.
For agent captures, the audit also counts status snapshots carrying the
deterministic `anomaly` or `degrading` link flags. A quiet trace can bound
observed false alerts, but cannot measure fault recall.

Keep raw traces, device/firmware IDs and site metadata. Freeze a device/time
holdout and a feature-schema hash **before fitting** any new model. Report
false alarms per router-day, outage recall, lead time and calibration on that
holdout. `field_model_accuracy_qualified=false` is intentional in the audit:
these captures and derived labels alone are no evidence that the current
weights work on T2. Missing duration flags remain missing; they are never
filled with synthetic airtime.

An injected deauthentication campaign must not be fed to natural-fault
training as if its losses had RF precursors. With the relay capture, its
same-boot relay probe, and root guard event log, run:

```sh
python3 tools/field-ai-capture/audit_injected_campaign.py \
  relay-status.jsonl relay-probe.json root-events
```

This checks ten fault/down marker pairs and matches any three-miss probe
outage to a fault command. It distinguishes local send errors from packets
transmitted without replies and reports injected precursor rows without
exporting them as natural positive labels. The root event timestamps are
second-resolution UTC, so a match must be within two seconds; unmatched
outages fail closed. Keep raw logs and their SHA-256 manifest with the report.

For the root T2, which runs the **controller** role, pass `-role controller`.
This captures topology/status and can be paired with a root-source traffic
probe, but it has no local station RF features to train or qualify the AI.
The auditor reports zero local AI feature rows for this role. Root and relay
probe traces are directional, independent evidence; do not join their uptime
values across different kernel boots.

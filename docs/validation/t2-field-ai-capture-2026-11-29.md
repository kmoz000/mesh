# Relay T2 field-AI capture pipeline check — 29 November 2026 UTC

A temporary ARM64 `field-ai-capture` binary, SHA-256
`5287fa3b246c0101ba47abfd901bd988acf86725b09190ee287935b641f3d43d`,
read the installed relay's atomically replaced `/tmp/wmesh-status.json` every
two seconds for 30 seconds. It did not change the daemon, radio, route or
configuration. Its 70 KB JSONL trace was copied privately to
`/tmp/wmesh-field-capture-relay-30s.jsonl` on the development host (SHA-256
`48a3e57cb7c7729e9516e3a79c3d5fed25e02456d6e3a8180b9ff4a4b260b2da`).
The trace is not published because the full status snapshot may contain site
and network metadata. The staged router binary and both temporary router
capture files were removed after verification.

The first collection attempt correctly marked 15/15 rows invalid because the
new collector expected a 16-byte agent boot ID. Actual agent status has an
8-byte boot ID. The validator was corrected and the capture repeated. The
successful run contained **15/15 valid snapshots**, one associated link per
snapshot, **15/15 without both TX and RX duration counters**, and **0/15
complete v1 neural-model samples**. The first captured status was about 1.3 s
old. These observations agree with the longer prior 900-sample T2 RF audit;
they do not constitute model-accuracy evidence or labels for an outage.

The installed daemon exposes `model_sample_complete` and duration availability,
but not the newly added per-counter availability flags or raw duration values.
Those additive status fields require a later candidate binary and a guarded
rollout. The collector preserves missing features as missing; the auditor
reports `field_model_accuracy_qualified=false`. A future field dataset must
pair same-boot status histories with an independent traffic probe, real fault
labels and a frozen device/time holdout before training or enabling a new
model.

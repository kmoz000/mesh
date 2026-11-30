# Paired field capture

Run the released `wmeshd predict-sample` binary on the radio host with an exact
interface, peer MAC, and verified V2 bundle. `-continue-on-missing` is opt-in;
without it, the command retains its original fail-fast behavior. Capture the
raw stream and an independent, same-boot, source-bound service probe together:

```sh
wmeshd predict-sample -interface csta5 -peer 02:00:00:00:00:01 \
  -model /tmp/verified-v2.bundle -samples 1800 -continue-on-missing > rf-raw.jsonl
python3 tools/field-service-eval/split_trace.py rf-raw.jsonl rf-sessions
```

The RF output records every scheduled two-second sample. Missing peer or
interface telemetry appears as a `missing_peer` row with a kernel uptime,
uncertainty, sample index, and reason; it carries no forecast. The next valid
peer observation starts a cold window. Keep `rf-raw.jsonl` as the original
audit record. The splitter validates boot, interface, ifindex, peer, cadence,
and cold boundaries, writes every gap to `manifest.json`, and produces one
replayable file per RF segment with eight or more observations. A shorter
segment remains in the manifest and on disk but cannot be scored.

Run `evaluate.py` once per replayable RF segment against the same independent
service JSONL. The evaluator verifies exact boot and service identity and
censors windows without qualifying service coverage. It does not infer a
service outage from missing RF data. Record probe fixture teardown time via
`--service-stop-uptime-ms` when applicable. A real gradual degradation and
subsequent independent service onset are still needed before claiming field
prediction accuracy.

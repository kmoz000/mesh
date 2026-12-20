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

## Prespecified rolling congestion outcome

Pass `--outcome congestion` to `evaluate.py` for the independent 100 ms
TCP exact-echo assay. The service JSONL needs the usual exact boot, interface,
source and destination identity plus `uptime_ms` (attempt start), `elapsed_ms`
(fresh connect plus exact echo), `scheduler_late_ms`, `uptime_error_ms`,
`echo_ok`, and an increasing scheduled `seq`. The legacy `--outcome outage`
default retains the original three-failed-echo label and input contract.

An attempt is slow when its echo fails or elapsed time exceeds 10 ms. Three
slow attempts in ten consecutive, fully observed scheduled attempts close a
congested window. Its onset is the closing attempt's **completion** time.
After an onset, ten continuous seconds of fully observed below-threshold
windows are needed before another incident can count. A missing sequence,
spacing outside 80–120 ms, scheduler delay over 20 ms, or uptime error over
10 ms breaks coverage and quiet-period continuity. The first seven unscored
RF rows are reported as warm-up and never treated as forecasts; the verified
RF splitter records separate missing-peer gaps.

A scored nonhealthy class is a warning. Positive RF windows need a fully
observed service path to an onset completed 2–10 seconds later. Negative RF
windows need a healthy rolling state at the RF sample and a fully observed,
below-threshold 12-second future. Other windows are censored. Reports give
both window counts and unique incident denominators; overlapping RF windows
do not create additional incidents. The option scores induced service
congestion, not attribution of its cause to RF or performance on naturally
occurring faults.

The report separately lists outages of three consecutive failed exact echoes,
dated at the first failed attempt in each observed run. They do not replace
the rolling congestion outcome or its forecast denominator.


Native-demand captures record AP role, observed frequency and channel width, and the native window's readiness in `native_context`. Native forecasts and each comparator use their own eligibility denominators. `model_coverage` reports predictions lacking oracle labels and oracle rows lacking a prediction. The congestion oracle preserves separate outcomes for RF-comparator abstentions. Four archived fixed-profile captures predate per-sample channel context. The evaluator recognizes those raw traces by digest and identifies their historical readiness proxy as `archived_fixed_profile`.

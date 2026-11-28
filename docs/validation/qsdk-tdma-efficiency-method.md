# QSDK TDMA efficiency sampling and conditional A/B method

This is an instrumentation method, not a measured TDMA benefit. The live T2
root's QSDK `wifi2` driver already reports TDMA enabled with a 5,000 Mbit/s
configured limit and 10 ms slots. The wmeshd nl80211 airtime-weight planner
is a separate feature. Neither scheduler performs client roaming or changes
the negotiated 160 MHz backhaul width.

## Read-only sample

Build `cmd/qsdk-tdma-sample` for the router's ARM64 userspace, or run it on a
host with a copied debugfs fixture via `--root`. On the router, sample the
radio while a separately logged, source-bound traffic trial runs:

```sh
qsdk-tdma-sample --radio wifi2 --interval 500ms --duration 30s > tdma.jsonl
```

The first JSON line records the driver configuration. Each later line records
the measured interval and per-station deltas of QSDK TX/RX queue outbound
bytes, drops and allocated slot time. The helper reads only `cfg` and `stats`;
it cannot change scheduling. It stops if the radio configuration or station
set changes, or if a used counter resets. The CLI bounds each run to 60 s and
600 windows. Its timestamps align the counter deltas with separately captured
`iperf3` throughput and source-bound ping latency.

`tx_driver_mbps` and `rx_driver_mbps` describe driver queue output over the
interval; they are not application goodput. `estimated_quota_use_pct` divides
TX queue bytes by the estimated slot-byte budget (`allocated slot time / slot
length × quota bytes`). It is reported only when all inputs exist and the
quota remains unchanged. It is not an RF airtime utilization percentage and
cannot identify MCS, spatial streams or roaming time.

## Conditional A/B/A trial

An off/on trial must not share a run with channel-width, AP, route or client
changes. First confirm independent management to both routers and stage a
router-local timed rollback that restores the exact QSDK `wireless.wifi2.tdma`
value and any required radio state. Record the configuration checksum and
driver `cfg` readback before each phase. If the independent path or rollback
cannot be verified, do not toggle the scheduler remotely.

1. **A1:** Use the existing QSDK TDMA setting. Hold channel, width, clients,
   placement and offered load fixed. Capture at least five 30 s runs in each
   traffic direction, with `qsdk-tdma-sample`, TCP goodput, retry/failure
   counters, and RTT p50/p95/p99 plus loss from the same wireless source IPs.
2. **B:** Under the timed rollback, disable only QSDK TDMA through a validated
   platform procedure, verify driver readback and
   station association, and repeat the identical trials. Exclude any radio
   restart/reassociation interval from the steady-state performance sample.
3. **A2:** Restore the original value, verify readback and configuration hash,
   and repeat. Compare B against both A phases and report per-run distributions,
   CPU use, queue drops, goodput and latency tails. A single high PHY rate or
   zero queue drops is not evidence of a throughput or roaming improvement.

This method does not prescribe a write payload for the QSDK `group` or `entry`
debugfs files; their format has not been verified. No TDMA setting was changed
while developing the sampler.

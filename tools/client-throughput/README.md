# Client throughput qualification runner

Run on the actual Wi-Fi client, with a wired `iperf3` server and independent
latency target reachable through the intended path. Start `iperf3 -s` on the
wired server. First retain a **raw 30-second wired baseline** JSON from the
same server and a suitable wired client, for example `iperf3 -c SERVER -t 30
-P 8 -J > wired-baseline.json`. The baseline must exceed the scenario target;
a 1 GbE endpoint cannot validate a 2 Gbit/s wireless claim.

Build `tools/t2-probe` for the client architecture. Record the client and AP
chipsets/firmware, actual association band/width, radio count, MLO state and
topology in a JSON object with `client`, `ap` and `radio` keys. Then run as
root or with `CAP_NET_RAW` on the Wi-Fi client:

```sh
python3 tools/client-throughput/measure.py \
  --interface wlan0 --source CLIENT_WIFI_IP --server WIRED_SERVER_IP \
  --probe-target WIRED_LATENCY_IP --probe-bin ./t2-probe \
  --scenario direct-root --metadata observed-capabilities.json \
  --wired-baseline-json wired-baseline.json --target-gbps 2.0 \
  --output-dir client-direct-root-run1
```

The runner performs five 30-second repetitions by default for each direction
and one/eight TCP streams (20 runs total). Every run has concurrent 100 ms
source-bound ICMP, plus pre/post `iw` association and Linux route readback.
It verifies that the source address belongs to the associated Wi-Fi interface
and that both the server and probe routes select that interface. It retains raw
`iperf3` JSON, probe JSON, link output and route snapshots, and stops if the
BSSID or selected route changes during a run or a probe has missed schedule
slots. It reports receiver
goodput grouped by direction and TCP stream count, retransmits, sampled loss and RTT p50/p95/p99. The TCP baseline and wireless runs must identify the requested server address and port and cover the requested duration. The runner checks every scheduled probe slot and preserves full precision when comparing goodput to the requested floor. The `--target-gbps`
option is scenario-specific and optional; it is **not** a protocol threshold.
Use `direct-root`, `client-relay` and `two-hop` as separate captures. Compare
multi-hop results to their own baselines, and pair roaming runs with
`tools/client-roam` rather than hiding a roam inside a throughput average.

The current T2 pair has no accessible 2×2 client plus independent wired test
server in the captured evidence, so this runner has no qualifying field
result yet. A client PHY rate or router-to-router backhaul result cannot fill
that gap.

## Qualifying loaded latency and loss

Add `--max-loaded-p95-ms 10 --max-loaded-loss-pct 0` to the example to
require each direction, stream count and repetition to meet both limits and
the 2 Gbit/s receiver floor. Either latency budget can be specified separately.
Choose budgets for the service being measured. Read
`all_runs_meet_service_budgets` in `summary.json` for the joint result and
`runs[].loaded_probe` for each measured interval. The existing
`all_runs_meet_target` field checks goodput alone, and the top-level fields of
each run still describe the entire probe including lead-in and tail.

The Linux runner records kernel boot identity and boot-clock readings around
iperf3. With process bounds A and B and the shorter observed TCP transfer
duration D, the transfer must cover B−D through A+D. The calculation caps D
at the requested duration and trims a millisecond for precision. Each eligible
ICMP send and its full one-second reply deadline must fit inside this common
window after accounting for the probe's uptime-anchor error and clock drift.
A suspend, clock mismatch, or ambiguous capture invalidates qualification.

At a 100 ms sampling interval at least 20 sends and 80% of the transfer's
expected slots and duration must be covered. The p95 uses nearest rank and
requires at least 20 replies. Loss counts all unanswered eligible sends.
Comparisons use unrounded measurements. Invalid coverage stops the run and
records the reason in `failure.json`. A completed measurement that misses a
budget records a false verdict in the summary.

# Synthetic roaming and link-loss game

`roam-game` runs a deterministic virtual-time packet model over explicit
pre-event and post-event paths. It is for testing assumptions and failure
handling. It does **not** predict or qualify Wi-Fi association time, client
roaming, MLO survival, RF airtime, or QSDK forwarding.

Run the checked-in scenario matrix:

```sh
go run ./tools/roam-game -input tools/roam-game/scenarios.json \
  -output tools/roam-game/results.json
```

Add `-packets` for a per-packet trace. The output includes the exact input,
delivery and drop counts, latency percentiles for before/handoff/after,
and an observed traffic gap. The gap is measured from the final delivered
pre-event packet to the first delivered post-event packet; it includes the
ordinary send interval and changed path latency. `excess_traffic_gap_us`
subtracts one configured packet interval. Neither is an observed radio roam
duration. If either side has no delivered packet, the gap is zero and the
delivery counts must be inspected.

All capacities, delays, recovery times, packet cadence, buffering and jitter
are explicit inputs. Wi-Fi generation, radio count and MLO capability validate
scenario consistency, but do not magically determine performance. With a
surviving MLO link, this model assumes zero forwarding pause and uses the
explicit post-event path. With no survivor, it applies the supplied recovery
time. Buffered packets enter the post-event path when recovery ends; old-path
packets still queued at cutover are dropped. Per-hop finite FIFO queues and
seeded jitter determine packet arrivals. The paths are independent and do not
model shared RF contention, client steering choices, security handshakes, or
driver behavior.

The matrix and its computed output are summarized in
[`docs/validation/roam-game-synthetic-2026-11-29.md`](../../docs/validation/roam-game-synthetic-2026-11-29.md).
Real qualification still uses [`tools/client-roam`](../client-roam/README.md)
with client and wired-server traces across at least ten real roams per
condition.

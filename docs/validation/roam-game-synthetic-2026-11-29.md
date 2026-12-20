# Deterministic client-path event simulation, 29 November 2026

The checked-in [scenario matrix](../../tools/roam-game/scenarios.json) varies
Wi-Fi 6/7 client capabilities, one/two radios, optional MLO, one/two forwarding
hops, synthetic link loss, handoff recovery, and client buffering. The
[runner](../../tools/roam-game/README.md) uses explicit virtual-time packet
queues. No scenario time or capacity was inferred from a device or driver.

`go run ./tools/roam-game -input tools/roam-game/scenarios.json -output
tools/roam-game/results.json` produced the checked-in
[results](../../tools/roam-game/results.json):

| Synthetic scenario | Assumed pause | Modeled traffic gap | Drops / 200 packets | Before / after p95 latency |
| --- | ---: | ---: | ---: | ---: |
| Wi-Fi 6 single-radio roam | 80 ms | 91.032 ms | 0 | 1.108 / 2.174 ms |
| Same roam, two-packet buffer | 80 ms | 91.124 ms | 6 | 1.108 / 2.151 ms |
| Wi-Fi 7 one-radio, no MLO roam | 50 ms | 60.680 ms | 0 | 1.002 / 1.965 ms |
| Wi-Fi 7 two-radio MLO, no link survives | 100 ms | 110.004 ms | 0 | 1.750 / 1.771 ms |
| Wi-Fi 7 two-radio MLO, one link survives | 0 ms | 10.055 ms | 0 | 1.740 / 1.760 ms |
| Wi-Fi 7 two-radio single-link roam | 65 ms | 75.947 ms | 0 | 0.999 / 1.962 ms |

The gap includes the configured 10 ms packet interval and path latency. The
MLO survivor's near-interval gap is a consequence of the **assumed** zero
pause; it is not a hardware MLO result. The queue and buffer cases expose
failure behavior under explicit assumptions, including six dropped packets
with a two-packet handoff buffer. A seeded jitter change changes the packet
trace, while the same seed reproduces it exactly. Tests also reject a Wi-Fi 6
MLO claim, link counts beyond available radios, malformed paths and event
times, and crediting old queued packets after a cutover.

SHA-256: scenario input
`62c19ebd43fd1ec7367820b737b94e478aa43dea3c41fe07995007bbcd72bc68`;
result JSON `0ebece6e532cb5fe0740d0dea370dccab4766b2cdcfed6b839752fb731b6152d`.

This simulation tests deterministic packet-path arithmetic and makes future
radio/client measurements comparable to a declared assumption. It does not
pass the [advertised client roaming or MLO gates](advertised-feature-acceptance.md).

Runtime audit found a separate implementation gap: `cmd/wmeshd/roles.go`
currently builds a targetless `steering.Request` for `HealRelocate`, while
`cmd/wmeshd/steer_linux.go` rejects targetless runtime requests. The
`steering.PlanTargetedRequest` helper is not connected to that runtime path.
That path concerns a node's backhaul station, not an arbitrary client, and
the observed BTM response callback explicitly does not verify a resulting
association. A real roaming claim needs verified client capabilities and a
target BSS, an issued request, client association outcome, and external
traffic measurements; this game supplies none of those observations.

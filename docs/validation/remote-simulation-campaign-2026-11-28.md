# Remote-only deterministic fault campaign — 28 November 2026 UTC

This campaign exercises release-candidate Go logic without changing either
router. It adds a 65,536-transition seeded run against the actual
`routefailover.Manager` transaction. The fake kernel injects address removal
and addition failures, post-effect route errors, stale/foreign ownership,
inspection failure, and appearance/disappearance of the external Ethernet
default. Every step asserts at most one backhaul address owner, that a reported
selected path owns the address, that a managed default never points to an
addressless interface, and that ownership inspection failures cause no writes.
The run exercised 57,403 injected cases, rejected 51,078 operations safely,
changed 40,928 selections, and modeled 9,266 Ethernet default events.

The authenticated protocol simulator runs ten diamond-topology trials each
for 8-second and 35-second parent-link faults. Across 470 graph snapshots it
checks that the lost directed edge disappears, the alternate parent's edges
remain visible, and full-snapshot reporting restores the original topology.
This establishes graph behavior, not client traffic or radio association.

Host `go test -race -count=10` repeated the campaign plus selected real wired,
agent restart, wrong-key, and replay tests. The
[captured result](evidence/remote-simulation-campaign/host-race-10x.txt) has
SHA-256 `b1a9210fc8b4ba6cc9b53cabfff9005371b51eec310321c45d2de9c2cd5257b1`.
The selected-test coverage was 72.1% of `internal/routefailover`, 78.0% of
`internal/sim`, 49.3% of `internal/uplink`, 37.3% of `internal/wmproto`, and
74.8% of `internal/agent` statements. These are selected-test package
coverage numbers, not product-wide coverage. Linux-only QSDK/MLO daemon tests
are excluded on this macOS host and still require Linux CI and hardware
qualification.

The simulated observations are exact and immediate; QSDK device join,
four-address forwarding, AP faults, packet loss, independent management and
field RF prediction are outside this harness. Passing these cases cannot
establish the live 5-second or 8-second traffic recovery gates.

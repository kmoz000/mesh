# Adaptive node path implementation sequence

This is the implementation path from the proposal-only v0.2.0-alpha.1 planner
to a field-qualified automatic parent switch. Each gate must pass before the
next component may affect a live radio. The two-router v0.1.0 installation
remains the rollback baseline.

## Gate 1 — Observe identities and candidates without changing a link

The opt-in v3 agent now has bounded read-only hostapd BSS identity and
supplicant BSS/scan-cache parsers. A background worker refreshes the snapshot;
the Report path only reads cached values. Owned AP records are selected by
the configured mesh SSID, not by a fixed interface name or radio count.
Publish actual BSSID, SSID, AKM, PMF when available, frequency, observed age,
source, and validity. The current association and an unassociated scan result
are distinct evidence. Unknown PMF, old cache age, ambiguous BSSID ownership,
or missing AP identity must fail closed. First compare parser output with the
[live readback](../validation/t2-candidate-discovery-readonly-2026-11-28.md).
Then trial any active scan on the two T2s under source-bound 100 ms traffic and
independent management, with a locally armed stop/rollback. Accept only if it
does not drop the existing 160 MHz association or cause route churn.

## Gate 2 — Versioned control messages, no actuation

Keep v2 as the default wire version. A v3-capable controller must continue to
serve v2 agents; it may send a v3 directive only after that agent proves v3
capability in the authenticated exchange. Extend the session-sealed Ack after a
fresh Report with a bounded directive ID, exact target NodeID+BSSID, radio and
frequency, and trial deadline. Extend the following Report with accepted,
applied or rolled-back outcome and observed BSSID. Reject stale generations,
duplicate IDs with changed payloads, invalid BSSID/frequency/security, unknown
versions and reserved bytes. Test mixed versions, replay, loss, reordering,
restarts and golden v2 bytes in the device-free protocol harness. Nothing in
this gate calls a radio or route API.

## Gate 3 — Current-tree decision and one-node transaction

The pure candidate-edge adapter now matches fresh authenticated node reports,
locally owned AP identity, candidate BSS, security and reported radio band and
role. It does not assume Wi-Fi 7, 320 MHz, two radios or MLO. Candidate cache
entries do not assert AP ownership or forwarding. Feed the runtime planner only
after this adapter is bound to the authenticated controller snapshots and
qualified on devices. Begin with uniform positive hop cost; do not derive
latency or throughput from PHY rate. Keep an explicit applied-parent tree, not
just the latest proposed tree. Before each move reject a target that is the node itself,
one of its descendants in the applied tree, unreachable, stale, or in a
different security domain. Serialize one pending switch, use hysteresis and a
minimum dwell for healthy paths, and bypass dwell only when the current path
is lost. Recompute after every outcome.

The agent, rather than hostapd BTM, changes its own backhaul STA. It snapshots
the exact prior association, address, route and bridge ownership; starts a
short local rollback timer; joins the exact target BSSID; checks WPA completion
and source-bound forwarding; then commits and reports success or restores the
prior state. The timer must work without controller contact. A controller Ack
is not a completion signal. Device-free simulation must inject message loss,
simultaneous failures, stale candidates, scan churn and command replay.

## Gate 4 — Hardware qualification and stable release

Two current T2s can verify read-only identity, scan safety, mixed v2/v3
operation, no-op commands, local rollback and no direct-link regression. A
third node and an external client are required to prove alternate-parent
failover and two-hop traffic. A fourth node supplies a diamond for concurrent
parent failures. For each fault run at least ten trials with 100 ms external
probes and source-bound TCP/UDP traffic. Require no forwarding loops,
duplicate route ownership or management loss, and client traffic back within
the existing 10 s alternate-parent gate. Record outage p50/p95/max, loss,
latency p50/p95/p99, and goodput in both directions. Promote to stable only
when these gates pass on a fixed source digest and the rollback baseline is
verified after every failure injection.

## AI and performance optimization

Keep the existing neural model in shadow mode. Its T2 duration inputs are
missing and its v1 rate scale saturates for Wi-Fi 7. Introduce a versioned
feature schema and train a new model on labeled multi-device histories before
its risk hint may adjust a bounded path cost. The deterministic identity,
freshness, security, reachability, loop, dwell and rollback gates remain
authoritative. Calibrate directional airtime, retry, delay and capacity
measurements under load before replacing the initial hop cost; measure
throughput and latency separately so one does not conceal a regression in the
other.

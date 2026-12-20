# Verified parent graph adapter

`pathEdgesFromReports` converts fresh, authenticated controller Reports into
directed child-to-parent edges for the deterministic parent planner. It accepts
only measured backhaul links marked locally bidirectional, with confidence at least
200, on a reported backhaul radio. It resolves a peer MAC only when exactly
one fresh node claims it through a v3 locally owned AP readback or an exact
`RadioRecord.MAC`, or when the controller supplies that exact BSSID from a
trusted local AP readback. Candidate scan-cache BSSIDs never claim ownership.
Conflicting and unknown identities produce no edge. No NodeID or Ethernet-MAC prefix is used.
The flag reflects local association, not a verified reverse forwarding path;
the graph is advisory until end-to-end path checks and rollback are wired.

Every accepted edge has cost **one hop**. This is a deterministic reachability
cost, not an estimated delay, airtime, throughput, or RF quality score. The
current T2 Reports do not provide a calibrated per-edge latency or capacity
metric, so the adapter does not invent one. It remains an advisory graph and
does not alter an association, route, bridge or radio.

The current `internal/radio/capability.go` `toRecord` does **not** populate
`RadioRecord.MAC`; many current Reports therefore have zero radio MACs. Also,
the physical radio MAC can differ from an AP BSSID. The opt-in v3 read-only AP
identity path can now supply a per-BSS ownership record, but it has not been
qualified on the installed T2 agents. Until those reports are observed,
node-to-node edges may be unresolved and the adapter will return no path
through them. A plan must not be actuated merely because a direct root edge
happens to resolve.

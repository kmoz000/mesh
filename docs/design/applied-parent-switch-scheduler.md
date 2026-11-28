# Applied-parent switch scheduling

`coord.NextParentSwitch` is a pure proposal gate. It accepts a fresh parent
plan, fresh verified candidate edges, and a separately observed **currently
applied** parent tree. It returns at most one transaction intent. It does not
send a command, change a radio, update a route, or claim that forwarding works.

The scheduler follows the proposed target's current parent chain to the root.
If that chain reaches the switching node, is cyclic, stale, unknown or
unverified, the target is rejected. This prevents a transient loop even when
several proposed changes would eventually form a loop-free tree. A healthy
current path respects the configured hold-down; a freshly observed failed
current link may use an eligible alternate immediately.

A pending command occupies the only switch slot until a fresh authenticated
outcome and an independent applied-parent observation agree on the target or
the restored original parent. Expiring the trial deadline changes the result
to `reconcile_required`; it never starts another command. This is essential
when the command or its acknowledgment was lost but the radio may have moved.

The caller must allocate and persist unique nonzero directive IDs, provide
authenticated and freshness-checked observations, bind a target BSSID to the
chosen parent NodeID, validate SSID/AKM/PMF and frequency, and perform an
agent-local timed rollback with a source-bound data-path check. The pure
scheduler cannot establish those facts. `PathEdge.Verified` on current T2
reports denotes a local association and unambiguous identity, not reverse
forwarding proof; until candidate scan and end-to-end evidence exist, no
transaction should be actuated.

Tests exercise a proposed final tree that would loop if applied out of order,
one-at-a-time scheduling, lost and late outcomes, hold-down and emergency
failover, stale proposals, stale candidate edges and alternate partitions.

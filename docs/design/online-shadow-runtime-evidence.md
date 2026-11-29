# Runtime evidence for V2 shadow adaptation

The agent can emit a local deterministic evidence event when
`WMESH_PREDICT_V2_EVIDENCE=1`. It is read-only and has no link, parent, radio,
client, route or model actuator. Each event comes from an eight-sample measured
backhaul station window and records the local rule bits, V2 features, exact
radio/peer/interface, kernel boot ID, bounded uptime, and an increasing process
sequence. It does not use the V2 model's verdict as a training label. The
existing V2 scorer and the deterministic live link flags remain separate.

Optional `WMESH_PREDICT_V2_SOURCE` and `WMESH_PREDICT_V2_TARGET` name the
source-bound probe path. For each event, the source must currently belong to
the measured interface, and `ip -4 route get TARGET from SOURCE` must return
that same interface and source. Failure leaves both addresses empty and emits
`source_route_unverified`. The configured strings alone never prove a path.
The event stream is bounded to 256 rows per process, once per measured
sample (at most once per second per link). It is opt-in because these JSON
lines currently reach the daemon log; operators must collect and rotate that
log rather than treating the overlay as unlimited evidence storage.

Every event currently has `high_confidence=false`, `attack_status=unknown`,
`outcome_status=not_observed` and `action_journal_state=not_verified`. This is
intentional. No on-device 100 ms source-bound traffic outcome feed or complete
RF/PMF attack counter collector is attached, and the daemon cannot attest that
no radio action occurred during a future outcome window. The online adapter
must reject this event as a pseudo-label. GPS absence is not an outage label;
GPS is not used by deterministic forwarding.

To turn this feed into continuous shadow learning, first add a trusted local
probe process with exact boot/source/device/target and complete 100 ms timing,
an action-free journal across each delayed outcome window, and explicit attack
counter presence. Correlate them with this event under one boot and link, then
run the bounded adapter against a frozen, versioned **multi-device and
time-separated field holdout**. A four-row synthetic holdout is only a unit
test fixture. Keep adaptation disabled if any independent evidence is missing
or suspected jamming/management attack is unresolved. No model output should
control a link until field accuracy and the separate actuation gate pass.

`tools/t2-probe -adaptation-evidence` now supplies a bounded, independent
traffic outcome file under `/tmp`. It verifies source/device/route before and
after probing, records boot continuity and a monotonic uptime run sequence,
and publishes a 0600 file without replacing existing evidence. The adapter
rejects ordinary probe reports and requires this strict profile. Its action
journal parser requires exact identity, complete uptime coverage and no
recorded actions; the current daemon does not produce that journal, so no
automatic update is authorized. The V2 state schema is now version 2 to
record the journal digest; a version 1 state must be migrated explicitly,
not silently reused.

The future journal producer must cover every local radio, association,
parent-trial, route, wired failover and client-steering action, including
controller-originated commands and external changes it can detect. A journal
with a gap, missing producer heartbeat, changed boot or any event in the
proposal-to-outcome window is unknown rather than action-free. A caller's
boolean assertion is insufficient.

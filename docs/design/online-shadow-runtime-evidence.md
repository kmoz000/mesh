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
The event stream is bounded to 10,000 rows per process, once per measured
sample (at most once per second per link).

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

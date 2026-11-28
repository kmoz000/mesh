# v3 parent directive wire slice

The default `Codec.Encode` still emits **byte-compatible v2** and advertises
v2. Both daemon roles default to v2. `-protocol-v3-experimental` must be set on
both controller and agent to exchange v3 Reports and Acks. This opt-in only
exercises authenticated capability negotiation and empty v3 bodies; it cannot
change a radio or route.

`EncodeCapableV2` emits the same v2 body and authenticates a max-version-3
advertisement in the 72-byte header. A caller may use `EncodeV3` only after a
fresh authenticated packet from the pinned peer boot proves that the peer
supports v3. `EncodeV3` rejects a v2 peer. The decoder accepts v1/v2/v3 and
parses each body according to its wire version; v2 Ack/Report layouts remain
unchanged.

The fixed v3 Ack keeps its v2 Report-acknowledgment prefix, then carries one
optional parent directive: monotonic ID, target NodeID and BSSID, local radio
index, frequency in MHz and a trial duration bounded to 120 seconds. It is
sealed under the existing session key. A v3 Report keeps v2 radio/link records
and appends one optional directive outcome with ID, state and observed BSSID.
The v3 Report then appends a two-byte big-endian extras length and up to 384
bytes of typed telemetry. The wire parser enforces the exact declared length,
the Report body limit and the datagram limit. This runtime slice sends no
extras and rejects received extras until a typed telemetry validator is wired
in. It also rejects any directive-bearing Ack and any nonempty outcome Report.
Absent fields must be all zero. Invalid BSSID, frequency, trial duration,
presence flags, or outcome state are rejected. The `DirectiveGate` binds an
accepted command to the current controller boot, agent boot, Report sequence
and exchange, and rejects duplicate or older IDs.

This is a **wire primitive**, not agent actuation. Runtime integration still
must prove peer capability per boot, issue a directive only after verified
candidate and current-tree safety checks, retain the pending ID until an
outcome Report, and validate the target locally. A station transaction must
use a local timed rollback and source-bound forwarding check before it reports
`applied`. A v2 Ack confirms a Report, never command completion. No feature
here relaxes the existing v2 replay/session exchange or legacy packet tests.

# Synthetic parent-switch transaction simulation

`internal/sim/path_transaction.go` drives the real deterministic parent planner,
applied-tree scheduler, v3 authenticated codec, directive replay gate, and v3
Report outcome parser with explicit virtual time. The association and
source-bound forwarding check are modeled events. It performs **no radio,
route or device I/O** and provides no measured T2 roaming result.

Run the focused scenarios:

```sh
go test ./internal/sim -run TestPathTransaction -count=1 -v
go test ./internal/coord -run TestParentSwitchResolvedRequiresPostIssueEvidence -count=1
```

The scenarios cover duplicate Acks, authenticated tampering, outcome Reports
delivered before or after independent applied-state observations, reordered and
duplicate Reports, a locally timed rollback without controller contact, a lost
command, and a lost outcome followed by retransmission. An unresolved command
keeps the single switch slot occupied after timeout; the scheduler does not
blindly retry while the radio may have moved. This favors safety, but means an
entirely lost command needs a separate trusted reconciliation path before
automatic progress can resume.

The simulation found and fixed one scheduler boundary: evidence stamped at the
same instant as directive issue could have reused the pretrial applied state
to release a rollback slot. Both the authenticated outcome and independent
applied observation now must be strictly newer than issue time.

The remaining hardware gates are unchanged: actual candidate BSSID/security
evidence, agent-local rollback of the real supplicant and route, source-bound
forwarding after the switch, and repeated external-client tests with an
alternate parent. Passing this simulation does not qualify those behaviors.

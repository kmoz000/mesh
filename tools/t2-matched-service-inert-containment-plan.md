# Loaded pilot: inert procd containment prototype

Status: source-only prototype, **live NO-GO**. Existing loaded host does not call `contain`; `LIVE_ADMISSION` and `GROUPED_LIVE_ADMISSION` remain false. Do not stage or run this actor on T2.

## Why the terminal contract changes

Stock procd `service delete` and `service signal` select a service by name and optional instance, without an expected PID/starttime. A separate ownership read cannot make the subsequent name stop atomic. This prototype adds `contain`/`contain_verify` and deliberately retains the nonce-unique procd instance and tmpfs stage for the rest of the boot. It never calls procd stop/delete on the contained state. A live exact watcher is therefore **contained**, not disarmed or service absent.

`contain` requires canonical root-owned state, `stopped`, all required launch intents and child owner/approval/exit receipts with exact exit status **0**, no extra launch/child/exit entries, no active/quarantine, the current procd command/PID/starttime, and a valid generation ledger. An aborted or partial arm cannot be labeled contained success; it remains retained and inconclusive. Under the same `tx.lock` used by reservation/stop, `contain` commits an exact boot/trial/role/PID/starttime `watch.freeze` and `contained` receipt. `contain_verify` independently checks both receipts and the still-live exact procd watcher. A crash after freeze but before contained receipt remains unresolved and cannot pass verification. `disarm` rejects a contained state.

The child launch path now takes `tx.lock`, checks freeze/stop/stopped and transaction owner immediately before forking, and holds the lock until the child writes its exact owner receipt. The child also requires a parent-created exact approval receipt before exec. On missing receipt, the parent writes stop/quarantine under lock and never publishes approval; a late child cannot emit payload. Stop and freeze cannot commit across an unreceipted fork. A later watcher registration rejects freeze before reserving any new launch intent and marks quarantine. If the contained watcher later dies, `contain_verify` fails; the retained stage/service is kept for read-only reconciliation, never replayed or retired by name.

## Disposable fault gates still required

1. Positive mock transaction: stop, verify, contain, exact live service/receipt/ledger, and no stage retirement.
2. Remove a child owner or change its exit status to nonzero before contain, or add an extra intent: freeze and contained receipts must stay absent. In a separate pre-receipt pause, hold the child past the parent receipt deadline, require stop/quarantine before release, then prove no payload begins.
3. Kill watcher before freeze, during freeze commit, and after freeze; require no new target, intent or child across procd respawn and retain raw generation/proc/service snapshots.
4. Stale and new generation mutation, malformed/unreadable `/proc`, foreign same-name replacement, and SSH caller loss: fail closed without name-based stop, terminal claim, replay or stage deletion.
5. Reboot/boot-id mismatch: old tmpfs namespace cannot be admitted. Bound and archive stage/service memory and tmpfs use per trial.

The initial optional VM `contain` case covers positive containment, missing owner/nonzero exit/extra intent refusal, name-stop refusal, post-freeze watcher SIGKILL, procd/process snapshots and no second ledger generation. Procd may respawn an unregistered process; that must be re-audited and cannot pass stale `contain_verify`. The optional case does not qualify the remaining faults or target QSDK behavior. The retained stage and service block new same-boot arms through `prior_idle`, and their memory/tmpfs budget must be admitted before staging.

For the archived ARM64 binaries, the root stage retains 713,328 B UDP plus 709,400 B RTT before guard/init/state overhead; the relay stage retains 713,328 B UDP. One watcher service/process per node remains allocated until reboot. Admission must measure each QSDK watcher RSS and stage/state bytes on a disposable or read-only-equivalent target, reserve that amount plus the separate per-flow file cap and log-growth window, and recheck the existing 64 MiB entry/48 MiB abort floors. No assumed RSS or free-space value qualifies the current `.51` node. `prior_idle` currently rejects contained states because they have no `disarmed` receipt, so this prototype permits only one same-boot arm and cannot implement the 18-arm ramp.

A single 5 Mb/s A feasibility arm would therefore **not** satisfy the preregistered matched A/B/C blocks. Subsequent arms require a separately reviewed safe inert-service release or a bounded multi-nonce retention budget and admission contract. This prototype does not add either mechanism.

## Separate no-payload target ABI gate

The current UDP binary offers only `tx`/`rx`; RTT offers `clock`/`probe`. `clock` tests execution but no socket. A reviewed, pinned `abi` mode must open and close the exact UDP and raw ICMP sockets with SO_BINDTODEVICE and IP_PKTINFO, verify bound interface and source, bind UDP to ephemeral port 0, and send **zero** packets. Run under an exact-PID, bounded one-shot guardian after fresh wired rescue and health readbacks, then check no listener/process remains and no route, bridge, firewall or radio changed. This requires separate VM and target admission; it does not prove 5 Mb/s payload behavior.

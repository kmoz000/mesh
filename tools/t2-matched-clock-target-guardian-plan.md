# Target clock guardian: source-only qualification plan

**Status: live admission disabled.** These new target files derive from the reviewed disposable real-artifact guardian (run 47579805784). They do not remove or modify the VM-only guardian. No target device has received this code.

## Exact interface

- Stage: root-owned, non-symlink `0700` `/tmp/wmesh-matched-clock-target-$nonce`, where nonce is 32 lower-case hex characters. A regular root-owned `0600` `.host-owner` contains exactly `boot nonce role`; the actor inventories hidden entries and rejects foreign names and broken symlinks. `/tmp` must be tmpfs, with free-space and source-size admission. On .51, read-only evidence found `/tmp` only 100,284 KiB free and a growing rsyslog `all.log`; staging is blocked until the space ceiling and log rotation are resolved separately.
- Service: `$stage/wmesh-clock-abi-$role-$nonce-watch`, role `root` or `relay`. Render init tokens `@ROLE@` and `@NONCE@`; no procd respawn or boot link. Guardian executable is `$stage/guardian.sh`. Its CLI is `ready|stop|verify|disarm ROLE NONCE32`; `stop` commits `stop.request` under the decision lock and returns before `stopped`.
- Inputs: exact static leaf, UDP clock and RTT clock hashes from the reviewed real-artifact VM. `$stage/deadline` is one decimal integer absolute `/proc/uptime` second, normally arm+45. A child release requires at least six seconds remaining. After stop, no further release is allowed; the watcher remains for cleanup until deadline+20, then quarantines if not disarmed.
- Receipts: `watch.initial`/`watch.ready` and `child.$role-{udp,rtt}.owner` are `boot nonce PID starttime`; `service.owned` is `boot nonce PID starttime service`; `child.*.exit` is one decimal status; `complete`, `stopped`, `stop.request` are `boot nonce`; `disarmed` is `boot nonce watcherPID watcherStart`. Disarm writes `service.stop.intent/owner/done`, `terminal.service.json`, and raw `terminal.watch.proc`, `terminal.stop-client.proc`, `terminal.child.$role-{udp,rtt}.proc` before the final marker. All receipts are root-owned, regular `0600` with one link; binaries/init are `0700`. Any symlink, foreign namespace entry or malformed receipt is quarantine.

## Lifecycle and independent proof

The no-respawn watcher publishes its exact initial/ready identity before launching a child. Launch intent, final child gate release and stop request share one kernel flock. The leaf owns its child receipt and kernel alarm/CPU/file caps. Only the two role-specific `clock` leaves may run; no probe, radio, route, bridge or firewall command is in this actor.

The host must first prove fresh boot, stage hashes/modes, procd instance `{}`, WAN/6 GHz/root health, direct .39 health and independent root→.51 eth5 key-auth rescue. It runs root then relay sequentially, each once. For each role: start the exact init service, require exact procd command/PID/start and owner receipt, wait for both zero-exit decimal clock outputs, commit stop, wait `stopped`, verify, disarm, then save raw final ubus and `/proc` receipts before checked stage retirement. SSH/ProxyCommand groups and output must be bounded independently of the device deadline. Failure or unknown identity is inconclusive; no replay. Host `LIVE_ADMISSION=False` remains the code gate.

Disarm holds the same decision lock through exact pre-stop service identity check, an FD9-closed direct `ubus service delete` child, a bounded child drain, procd `{}` and exact watcher/leaf exit proof, then terminal receipt commit. The child itself rechecks exact service identity immediately before `exec ubus`; it cannot leave an rc.common/ubus descendant after its PID exits. A changed same-name instance is refused and quarantined. The unique 128-bit service namespace reduces accidental replacement, but procd service actions are not atomic with external root actors; a hostile replacement between final read and procd delete remains a separate review gate. Unreadable `/proc`, SIGSTOP or D-state never counts as terminal.

## Disposable QEMU fault matrix before any live review

Use official hashed OpenWrt 24.10.4 ARM64 QEMU, root-only sentinel, T2 interface/address rejection and actual archived binaries. Keep the guest result and raw tar on pass or failure.

1. Normal root and relay no-traffic clocks: exact positive decimal outputs, zero child exits, terminal service `{}`, checked raw watcher/stop-client/child process receipts, byte-equal link/route/rule/UDP snapshots.
2. Stop/launch race and stopped watcher: stop request prevents a later gate release; SIGSTOP watcher cannot yield `stopped` or `disarmed`, then exact fixture cleanup proves no owned process remains.
3. Same-name, same-command replacement with a new PID/start: disarm refuses the foreign instance, proves its exact identity and command remain unchanged, then fixture stops it separately. A second case blocks the direct stop child before `exec ubus`; its bounded drain must prevent any late name-delete after the parent exits.
4. QEMU-only unreadable-`/proc` injection: guardian quarantines, preserves service, and never emits `disarmed`. Injection is ignored on non-QEMU targets, where the unexpected marker itself fails namespace admission.
5. Actual localhost SSH caller loss: host kills the exact SSH process group after `ready` while procd watcher remains live, reconnects over a new SSH session, and completes stop/verify/disarm with raw final receipts. This proves only the disposable VM transport fault, not T2 wired rescue.

Remaining production blockers include unrun target actor faults, QSDK Linux 5.4 syscall and BusyBox parity, absolute bounds for external `ls`/`sha256sum`/`ubus` reads, procd check-to-stop replacement semantics, and the .51 tmpfs space issue. No production staging or live clocks until independent reviewer signoff on those gates.

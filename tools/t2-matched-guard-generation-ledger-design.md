# Same-boot procd watcher generation ledger — source-only design

Status: **NO-GO live**. The current guard overwrites `watch.ready` on respawn. A pilot host polling over SSH can miss a short-lived intermediate watcher, so the qualified A→B→C VM archive does not make a live host observer complete. Keep pilot and ramp `LIVE_ADMISSION=False`.

## Proposed guard diff

Use the existing private root-owned `/tmp/run/wmesh-matched-service-v1-$role-$trial` state and `tx.lock`. Add immutable files `watch.gen.000001`, `watch.gen.000002`, … containing exactly `boot nonce sequence PID starttime\n` (decimal PID/start, fixed-width sequence). This is a same-boot append-only *file set*: no file may be overwritten or removed during an armed trial. At watcher entry, before `watch.ready`, `active`, any intent or child fork:

1. Under the bounded `tx.lock`, enumerate only canonical `watch.gen.[0-9]{6}` regular files, root `0600`, one link, and reject symlinks, gaps, duplicates, malformed lines, wrong boot/nonce or unexpected files. Check `watch.initial` agrees with generation 1 if it exists. Check every earlier exact `(PID,starttime)` is exited via a checked `/proc` read. An unreadable `/proc` remains unknown and quarantines the trial.
2. Write the next generation with shell built-in `printf` to an exclusively created file (`set -C`/noclobber, mode `0600`) while holding the lock; verify its full bytes and ownership before unlocking. A crash after exclusive creation but before a full line leaves a malformed file and quarantines the next watcher. This is intentionally fail-closed. Do not fork `ln`, `mv`, `sha256sum` or `cat` while retaining FD9; if an external read-only checker is unavoidable, close FD9 in that child. Avoid external mutating children in this critical section.
3. Publish/refresh `watch.ready` from the newly committed generation only after the ledger readback. Treat `watch.ready` as a cache. `watch_registered`, `arm`, `launch`, `stop`, `verify` and `disarm` must require ready = highest committed generation and exact procd PID/command/start. If ready is stale, partial or mismatched, reject and allow only bounded cleanup. The first generation still owns `watch.initial`.
4. On disarm, freeze the ledger by creating a checked terminal receipt with highest sequence and exact service absence; re-enumerate the full ledger, prove every generation exited, then record `disarmed`. Prior-trial admission must also validate the complete retained ledger and terminal marker, not only the last ready PID. Keep prior stopped history immutable until reviewed cleanup.

The kernel lock serializes registration with stop/launch, and the exclusive file creation ensures a killed watcher cannot publish a late generation after a new watcher takes over. A crash or malformed ledger never authorizes a new child. The ledger lives in tmpfs, so this contract covers same-boot procd respawn; reboot clears the temporary trial and its traffic. A separate boot-autostart check remains required.

## Host binding

After every arm/launch/stop and at terminal cleanup, fetch a checked ledger snapshot plus procd JSON and `/proc` data over wired SSH. The **current** highest generation must match independently read procd PID/command and `/proc` starttime. Earlier generations may have occurred between SSH polls; the complete append-only ledger plus checked exact exits is their proof. The host must compare successive ledger snapshots by prefix and reject truncation or rewrite. It may accept a new current watcher only after every prior exact identity's exit is checked. At terminal, every committed ledger identity and every mandatory role/arm child must be exited; service `{}`, no active/quarantine, stopped/disarmed and unchanged network readback are required. A ledger gap or unexplained rewrite is **inconclusive**, not silently skipped.

The current pure contract's `procd_generations` argument was intentionally supplied by the disposable fixture's A/B/C raw snapshots. Before live host wiring, replace that input with a separately reviewed ledger adapter: compare the current generation to procd, compare earlier generations to immutable ledger files and exact exit proofs, and retain each fetched ledger snapshot. Do not fabricate missing intermediate procd snapshots.

## Disposable VM fault matrix

- Normal arm: generation 1 committed before ready/receiver; stop and disarm freeze ledger.
- SIGKILL before exclusive create; respawn commits generation 1 without child duplication.
- SIGKILL after exclusive create but before complete line; malformed receipt quarantines; no second writer or child.
- SIGKILL after committed generation but before ready; respawn appends next generation only after exact old exit; A→B→C archive detects B even if host polls only A/C.
- PID reuse, unreadable `/proc`, foreign/symlink/gapped generation and lock-holding child: fail closed, preserve prior state, bounded cleanup. Inject an external command hung during registration to prove FD9 cannot be inherited into a mutator.
- Stop concurrent with registration/launch, watcher SIGSTOP, and late child exit: terminal cannot claim disarmed until all generations and children are gone.
- Reboot/boot-link simulation: no guard or helper autostart after tmpfs loss.

The minimal next test is a **new disposable OpenWrt procd fixture** running the unchanged synthetic no-traffic helper with a ledger-prototype guard. It must archive raw per-generation ubus/proc, ledger bytes and terminal network state, and run host parser mutations for missing B, malformed line and unreadable stat. No hosted dispatch until exact source/workflow pins and reviewer audit.

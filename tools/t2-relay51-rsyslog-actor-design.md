# Relay .51 rsyslog log recovery actor — design, live NO-GO

This is a source-only design for the state found in
`docs/validation/t2-relay51-tmpfs-readonly-2026-12-06.md`. It does not enable
`tools/t2-relay51-rsyslog-recovery-host.py`'s `recover` mode. No T2 contact or
mutation occurred while preparing this design.

## Evidence and exact claim

The pinned writer was PID 1521 holding `/tmp/log/all.log` fd 11; the log was
~765 MB and `/tmp` had ~100 MiB free. Cron invokes logrotate hourly. A later read-only `logrotate -d`
receipt in `docs/validation/evidence/t2-relay51-rsyslog-logrotate-debug-2026-12-06/`
shows the installed binary ignores `/etc/logrotate.conf` because its mode is
0664 (group writable), and handles zero logs. That explains the missing
archives in the present configuration; the observed postrotate `/dev/nul`
typo is a separate latent problem. This no-op is **not** a durable cron
exclusion: mode/content could change, or a manual rotation could use another
config. Generic logrotate documentation says it normally locks its state file,
but this does not prove the installed QSDK binary's behavior. Rsyslog's file-output documentation says HUP closes/reopens externally
rotated files; it does not prove event-level delivery for this exact config and
binary. References: [logrotate manual](https://man7.org/linux/man-pages/man8/logrotate.8.html),
[rsyslog omfile](https://docs.rsyslog.com/doc/reference/parameters/omfile-file.html).

The strongest attainable same-boot claim without producer sequence numbers is
**preservation of bytes already written to the old inode**. Event loss in
rsyslog's in-memory queue during HUP is a separate question. Reboot before the
closed-inode delta is copied off tmpfs also breaks full-byte preservation.

## Proposed ownership and timing

A fresh 128-bit transaction ID names a private root-owned 0700 directory on
`/tmp`, an off-device 0700 archive, and a unique old-log path inside the private
same-filesystem directory. `intent` is O_EXCL0600 and records boot ID, writer
PID/start, fd number, old device/inode, prefix length/hash, cron/logrotate
hashes, exact deadline and actor identity. The host fsyncs the off-device
prefix and directory *before* the device actor is armed. The actor uses procd
with a one-shot service plus an independently supervised deadline watcher;
responders reconcile by ID, never replay a lost SSH reply. The watcher and
actor share one kernel flock for state transitions, but each external child
has an exact PID/start receipt and bounded TERM/KILL/drain. Unknown or D-state
children quarantine; the deadline is an alarm, not a guarantee of cleanup.

Before rename, the actor proves the exact installed logrotate's exclusion
behavior. One possible path is a checked state-file lock **only after that
behavior is proven**; another is a frozen 0664/config-hash/debug-zero-log
receipt for the entire short window, with a separate guard against manual
rotation. It checks cron PID/start, crontab/config/state hashes and no existing
logrotate process. If using a lock, hold it through old-fd closure and cleanup. If the actor dies, the
lock releases; on respawn it must re-read all inodes/fds and quarantine if
cron or any other owner changed state. Merely choosing a non-hourly minute is
not exclusion. Stopping crond would require a second boot-persistent actor to
restore it after host/actor loss, so it is not part of this candidate.

## State machine

| Durable state | Actor action on exact same boot | Crash or SSH-loss recovery |
| --- | --- | --- |
| `prepared` | Verify off-device prefix receipt and exact active fd/inode. | No log mutation; retain prefix. |
| `rename.intent` | Recheck inode, then rename only `all.log` to private old path on the same tmpfs. | Inspect both paths and fd before any retry. If old path has pinned inode and active path absent, continue. Any other shape quarantines. |
| `renamed` | Signal exact rsyslog process with a PID-safe primitive, then poll boundedly for old fd closure and a different new inode/fd at `all.log`. | If old remains active, re-evaluate exact PID/start and signal only if still owned. If identity changed, retain both files and quarantine. |
| `new_writer` | Pin final old size M, stream `[N,M)` off-device, fsync, compare local concatenated hash with checked remote full-old SHA-256. | Old path remains in private directory until host confirms durable archive. Reconnect by ID; no duplicate rename or HUP. |
| `archived` | Recheck old path device/inode/nlink, no process fd to it, new writer fd/inode, cron lock and health; unlink only private old path. | Any uncertainty retains old path. Never truncate active `all.log`. |
| `terminal` | Release lock, verify cron and writer state, full network health and receipts. | Keep immutable result and exact old-file deletion receipt. |

The actor cannot safely use ordinary `kill -HUP PID` as a proof of exact
identity: PID reuse is possible between `/proc` read and signal. A reviewed
small static `pidfd_open`/`pidfd_send_signal` helper, or another demonstrated
atomic process-identity mechanism on QSDK kernel 5.4.213, is required. A
similar compare-before-rename race needs ownership of the target directory
and verified logrotate exclusion; on a mismatch the actor must not move or
unlink any file.

## Mandatory disposable faults before live consideration

- SSH loss after prefix fsync, after rename intent, after rename, after HUP,
  after new-writer proof, and after delta fsync; reconnect by exact ID.
- Actor SIGKILL/respawn, watcher SIGKILL, stopped watcher, unreadable `/proc`,
  PID reuse/same-command replacement, blocked `mv`/signal/stat/unlink and
  late child completion. No second mutator while first child can act.
- Exact installed logrotate lock behavior: concurrent cron-like invocation
  cannot rename the file during held lock. If this fails, stop this design.
- Rsyslog HUP with active synthetic logging: old fd closes, new fd opens,
  byte sequence is complete, and queue behavior is measured. No lossless
  event claim without an independent producer sequence/acknowledgment.
- Reboot at each state. Because `/tmp` and actor receipts disappear on reboot,
  full log preservation cannot be claimed without a separately reviewed
  persistent/off-device journal. A rebooting device must not silently report
  success for an unfinished transaction.

## Safe interim action

An off-device exact-prefix copy is read-only and can preserve bytes already
sampled, but frees **no** tmpfs space. Repairing the logrotate configuration's 0664 mode and `/dev/nul` typo
may restore scheduled rotation after a separate exact config/cron review, but
**do not chmod now**: with only ~100 MiB free, rotation/compression peak space
and HUP/restart behavior are unproven. Normal supervised rotation still needs
a bounded handoff and archive proof. Active-file `copytruncate`, an unguarded reboot, or unlinking
an open inode cannot meet this plan's byte-preservation claim. Current verdict:
**NO-GO for mutation**. Keep the clock and pilot admission gates separate.

# Relay .51 rsyslog tmpfs recovery — source-only, live NO-GO

This plan addresses the 2026-12-06 read-only finding in
`docs/validation/t2-relay51-tmpfs-readonly-2026-12-06.md`. The companion host
program is **inert by default**. No log, cron, service, route, bridge, or radio
change is authorized by this document.

## Fixed scope and admission

- Use a fresh, dedicated pinned-hosts file with exactly the root .38 and relay
  .51 SSH entries. Authenticate Mac to root .38, then root .38 to relay .51 over
  eth5. Require relay `SSH_CONNECTION` source `192.168.24.250`, destination
  `192.168.24.245:22001`, plus root route and source readback. Disable SSH
  multiplexing. Bound every SSH process group, including its ProxyCommand.
- Pin fresh .51 boot ID, `/tmp` filesystem type, `all.log` resolved path,
  device/inode/size/nlink, exact rsyslog PID/starttime/command and its one
  matching output fd. Reject a second writer, deleted fd, symlink, changed
  inode, unknown `/proc` state, or any existing recovery state. Read back
  .38 WAN/6 GHz, direct .39 management and .51 eth5/6 GHz/5 GHz/routes before
  and after. Archive only non-secret process and health receipts.
- Pin `/etc/crontabs/root`, `/etc/logrotate.conf`, logrotate state file, cron
  PID/starttime/command, and absence of any running logrotate. Current cron
  invokes logrotate hourly. A minute-of-hour check alone does **not** exclude
  a concurrent manual or delayed rotation.

## Proposed bounded transaction, pending independent cleanup actor

1. Create a deterministic off-device transaction directory with `O_EXCL`,
   mode 0700, and `prefix.bin` with `O_EXCL`, mode 0600. Read exactly the pinned
   byte range `[0,N)` from the **still active** inode, stream with bounded
   SSH/process-group I/O, and save byte count and SHA-256. An interrupted or
   short read is quarantined locally and cannot advance.
2. Exclude cron/logrotate with a device-local mechanism proven to survive SSH
   loss, not merely a host-side check. Re-read exact writer PID/start/fd/inode
   and require file size >= N. Commit a tiny device-local intent before any
   rename. An independent bounded actor must retain the ability to finish or
   quarantine the handoff if the host or its SSH transport disappears.
3. Rename only the exact active inode to a unique same-filesystem name, then
   HUP only the rechecked exact rsyslog PID/start. The actor must prove the old
   fd closed and a **different** new fd/inode opened at `all.log`. If either
   read is unknown, leave both files, preserve cron exclusion, and alarm over
   independent wired management. Never truncate the active file.
4. After old fd closure, pin its final size M. Stream `[N,M)` to off-device
   `delta.bin` with O_EXCL0600, and prove `len(prefix)+len(delta)=M` and the
   concatenated local SHA-256 equals a checked remote SHA-256 of the closed
   old inode. Recheck old inode, nlink, fd absence and new writer inode before
   unlinking **only** that closed old path. Any mismatch retains both files.
5. Restore and verify cron, original rsyslog service identity or the observed
   new identity, `/tmp` headroom and all network health. Persist immutable
   before/after/terminal receipts and SHA256SUMS. On SSH loss, reconnect by
   deterministic transaction ID; never replay rename/HUP or delete based on
   a lost reply.

## Current hard blockers

A later read-only `logrotate -d` receipt in
`docs/validation/evidence/t2-relay51-rsyslog-logrotate-debug-2026-12-06/`
shows the installed binary ignores the current 0664 group-writable config and
handles zero logs. This explains the absent archives but does not make cron
exclusion durable if mode/config changes or another config is invoked. The
evidence does not prove that OpenWrt logrotate honors an external lock.
Stopping crond alone is unsafe without an independent same-boot restoration
actor. The device also has no confirmed general `timeout` command; `mv`, HUP,
`stat`, and fd reads need bounded child ownership and quarantine on D-state or
unreadable `/proc`. Until cron exclusion, autonomous handoff, and bounded
old-inode deletion pass disposable OpenWrt/procd faults, the program keeps
`LIVE_ADMISSION = False` and exposes **no** mutating mode. A live read-only
preflight may be reviewed separately; no archive or rotation has been run.

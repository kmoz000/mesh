# Disposable hole-punch fixture (source-only)

`t2_relay51_holepunch_vm.py` has no target log path or SSH code. Its shell
fixture requires root, `RUNNER_TEMP`, a fresh private 0700 tmpfs mount, an
exact root-owned 0600 VM sentinel, and an off-mount private 0700 archive. It
rejects T2 interface names and addresses. It creates only `all.log.synthetic`
under that mount. Do not run it on .51 or treat an Ubuntu result as QSDK proof.

The planned hosted cases are a 16 MiB positive, a 16 MiB injected abort after
the first punch but before its done receipt, three exact-process fault cases
(SIGKILL before owner, SIGKILL after first punch, and a two-second deadline
while the actor is stopped after punch), and an 800 MiB positive.
Every case makes a real allocated prefix plus 123 archived tail bytes and an
unarchived suffix; it fsyncs the off-mount copy, writes a manifest and finally
a completion hash. It verifies the archive digest and current prefix before
any punch. A forked direct child writes through a checked O_APPEND FD while
the actor punches 4 MiB page-aligned chunks. Per-chunk intent, before/after
inode blocks/free space/writer FD state, and done receipts are fsynced. The
actor checks zeroed punched bytes, unchanged archived partial page and
unarchived suffix, every appended tag against exact sequential timestamp
rows, and writer terminal state. Each tag and timing write checks its byte
count. It gates maximum punch syscall latency and writer gap at 500 ms each
and actor peak RSS at 256 MiB, recording the measurements.

The injected abort must leave an intent without done or complete, a
quarantine receipt, exact zeroed first-chunk proof, and a reaped writer. The
child writes its own PID/start/FD receipt before appending and uses
PDEATHSIG SIGKILL. The shell requires exact actor and writer terminal
readback before deleting any archive or unmounting. Failure retains both
private paths as quarantined runner-local evidence. It retains only small
receipts and hashes in the upload; the 800 MiB synthetic file is excluded.
Timeout, mount cleanup, or unknown writer terminal is a failed diagnostic,
never a positive marker.

The retained private mount and archive exist only until the disposable hosted
runner is destroyed. This is a VM fault observation, not durable recovery for
a target. The workflow limits uploaded raw bytes and never uploads the large
synthetic prefix.

The external fault harness pins the actor's direct unreaped PID/start and
checks its VM pause receipt before SIGKILL. Post-punch cases pin the
child-owned writer PID/start, wait for both exact identities to disappear,
and require no done/complete receipt. They retain the private archive and
mounted stage with a quarantine path marker. The same terminal parser rejects
malformed and simulated unreadable `/proc` stat input; unknown cannot be
interpreted as process absence.

This first fixture does not test SSH loss, reboot, concurrent historical
readers, QSDK fallocate support, or the live rsyslog inode. It has
no independent device guardian. These remain mandatory separate gates before
any target proposal. The existing .51 archive admission is closed by the
64 MiB floor and Mac swap gate; a hole punch cannot precede a durable exact
off-device archive.

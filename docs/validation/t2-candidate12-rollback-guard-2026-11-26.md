# Candidate12 staged-install rollback guard, 26 November 2026

The [guard](../../tools/t2-candidate12-rollback-guard.sh) and
[wrapper](../../tools/t2-install-staged-candidate12.sh) are local candidate12
tooling. They do not change the frozen candidate11 source or archive. Copy both
scripts and the existing `t2-install-staged-candidate.sh` to `/root` on the
router before a staged install. Set `ROLE`, `EXPECTED_SHA256`, `CANDIDATE`, and
a unique `TRIAL_ID`, then run the wrapper. `ROLLBACK_SECONDS` defaults to 180
and accepts 30–900 seconds.

The wrapper snapshots `/usr/sbin/wmeshd`, `/etc/config/wmesh`, both procd
scripts, and `/usr/libexec/wmeshd-root-ap` in a mode-0700 directory under
`/root/wmeshd-candidate12-<ID>`. It verifies the staged candidate hash and UCI
role, starts a router-local detached guard, verifies the guard's PID and ready
marker, then calls the existing staged installer with an explicit backup path.
Successful post-restart validation commits the trial and disarms the guard.
Installer failure invokes rollback immediately. Loss of the initiating SSH
shell leaves the guard running to restore the snapshot at the deadline. If a
restored service restart fails, the detached watcher records a retry count and
tries again every two seconds until the files and service are restored. The
guard remains armed during those retries; its log and
`rollback.retry-count` in the snapshot directory make the failure visible.

The [OpenWrt ARM64 VM run](t2-candidate12-rollback-vm-2026-11-26.txt) killed
the initiating wrapper after changing all five files. After 30 seconds, the
guard restored every old SHA-256. The first mock service restart failed, the
watcher retried successfully, removed its PID and ready markers, and the test
removed its disposable VM fixture. The test used mock daemon and service
files; it did not exercise a QSDK restart, actual radio state, or a router
reboot. The timer is process-local and is not a reboot-persistent recovery
mechanism. No T2 was accessed for this test.

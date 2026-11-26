# Candidate12 boot rollback prototype, 26 November 2026

The [candidate12 wrapper](../../tools/t2-install-staged-candidate12.sh) now
installs a distinct [early rc.common service](../../tools/t2-candidate12-boot-guard.sh)
at `S15wmeshd-candidate12-rollback` before invoking the staged installer. The
packaged root AP and daemon services start at `S98` and `S99`. A snapshot of the
old daemon, UCI config, and service files lives under
`/root/wmeshd-candidate12-<ID>`. The wrapper enables the boot hook, writes an
active marker, and calls `sync` before changing the daemon. It refuses a new
trial if an earlier hook or active marker remains.

If the router reboots while the trial is armed, the early hook verifies the
snapshot and restores the saved files without restarting services; normal
OpenWrt startup can then start the restored services. It removes its active
marker and init symlink after restoration. A successful validation writes and
syncs a committed marker before disarming, so a reboot during disarm keeps the
validated candidate. If boot restoration fails, the hook leaves its marker
and init service in place and removes the staged daemon's execute permission,
preventing its later service start; recovery then needs operator access.

The [OpenWrt 24.10.4 ARM64 reboot trial](t2-candidate12-boot-vm-2026-11-26.txt)
armed the guard, killed the initiating shell after changing all five files,
rebooted before its 180-second timer, and verified that every original file
hash was restored and the boot hook disarmed. The [commit trial](t2-candidate12-commit-vm-2026-11-26.txt)
validated an explicit disarm, rebooted, and verified that the committed files
remained installed. The [timed trial](t2-candidate12-rollback-vm-2026-11-26.txt)
still passes with the boot hook armed: its first mock service restart fails,
then the watcher retries successfully and removes both timer and boot hooks.
Each fixture was removed from the VM. No T2 router was accessed.

This advances the **local OpenWrt VM gate only**. QSDK/OpenWrt 19.07 has not
been reboot-tested with this hook, and the VM uses mock service files rather
than the vendor AP/supplicant stack. The production rollback gate remains
open until a guarded T2 reboot proves persistent `/root` and `/etc` storage,
early hook ordering, exact file restoration, and independent management after
failure and explicit disarm.

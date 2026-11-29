# Retained MLD interfaces for a BSS-only trial

The root T2 currently retains `wmmld0`, `wmml1`, and `wmml3` from earlier
trials. Its two link BSSes were enabled together in one guarded pilot while
the independent 6595 MHz fallback carried 300/300 100 ms probes. Those
interfaces lack a same-boot creation receipt and **cannot** be treated as
owned netdevs or deleted by the MLO AP controller.

`mloap.AcquireRetainedBSSLease` is a separate read-only path for using such
interfaces in a BSS-only trial. It requires a valid dynamic profile, a live
independent fallback verifier, the MLD parent already attached to the
expected bridge, no active trial BSS socket, and exact current-boot readback
of each interface's ifindex, MAC, radio PHY, MLD membership, AP type, down
flag, channel, width, center frequency, and EHT AP capability. It requires
an active, private 0600 bridge-attach receipt with exact boot, MLD ifindex,
MAC, bridge, two distinct live watchdog PIDs plus `/proc` start ticks, and a monotonic uptime
deadline within 180 seconds. A bridge
membership alone no longer authorizes the lease. It snapshots those values
in a root-owned 0600 manifest with `scope=retained_bss_only`; existing manifests
are never replaced. `ProvisionOwnerManifest` refuses that scope as a creation
receipt. The existing `mloap.Trial` guard removes only hostapd BSSes and
never deletes or downs a netdev.

The lease does not attach the parent bridge, create a link, start hostapd,
or prove QSDK AP/STA coexistence. `tools/t2-mlo-parent-bridge-guard.sh`
owns only the retained parent's temporary bridge membership. Install its
`tools/t2-mlo-parent-bridge-boot-hook.sh` as an early OpenWrt init service
before a trial using `tools/t2-mlo-parent-bridge-install.sh install` with the
staged guard script, cross-compiled `cmd/mlo-bridge-runner` binary, and boot
hook script. The installer writes root-owned binaries and a private SHA-256
manifest, then enables `/etc/rc.d/S05mlo-parent-bridge-restore`; its `remove`
operation refuses to delete modified artifacts or an un-restored trial.
`start` refuses to arm if any installed artifact hash, ownership, or hook
target differs. `start` accepts the observed boot ID, parent ifindex/MAC,
target bridge, a 5–180 second duration, and a root-owned executable fallback
probe. It refuses an already-bridged parent or preflight drift, starts
two independent detached router-local watchers before attachment, serializes attach/restore
with `flock`, bounds each probe and `ip` operation to two seconds through a
separate process-group runner that kills descendants, and checks
monotonic uptime before and after attach. It confirms fallback after
attachment and writes the lease receipt. While that receipt is active, the primary
watcher checks the original fallback probe digest and runs the probe again after
each one-second sleep. A failed probe starts rollback immediately. The backup
watcher independently enforces the original deadline. `stop` and the watchdog detach
only that exact parent when its identity and target master still match.
On a new boot, `boot-restore` clears the expired receipt without changing
new-boot interfaces. A changed identity or foreign master leaves the state
for investigation instead of detaching an interface it cannot prove it owns.
The existing `root-ap mlo-preflight` also requires private SAE material, exact
fallback on a disjoint radio, and independent management evidence. The
retained lease must be discarded after this boot; a changed ifindex, MAC,
PHY, channel or bridge makes subsequent `VerifyOwned` fail closed.

This closes a software ownership/readback gap for the **root BSS-only** step.
It does not enable relay MLO association, two-link forwarding, a one-link
survivor, or a production VIF provisioner. The QSDK MLD-parent creation and
safe deletion path remains unqualified; `PlanVIFProvision` continues to
reject a new provisioning transaction without those platform operations.

Verification for the original lease: `go test ./internal/mloap -count=1`
passed on macOS and in a root Linux container. The bridge-attach follow-up
has twelve mock-sysfs shell fault tests, including SIGKILL of the primary
watcher with backup restore at deadline, two process-group runner tests, and a
Linux arm64 test-binary build. The install/remove script has syntax checks
and passed an [isolated install/remove rehearsal on the root T2](../validation/t2-mlo-probe-runner-target-2026-11-29.md).
The root and relay management paths still depend on tunnels. A previous live MLO
operation interrupted both until rollback. The live root bridge attachment and
radio survival trials therefore remain outstanding. Fault tests reject changed netdev identity, MLD-phy
membership, active BSS, missing EHT capability, broken fallback, and use of
the retained lease as a creation receipt. No router was changed.

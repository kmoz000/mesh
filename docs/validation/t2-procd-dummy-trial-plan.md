# Reversible QSDK dummy procd fault trial

`tools/t2-procd-dummy-trial.py` stages a disposable service named
`cameshd-procd-trial-<16-hex-token>` on one T2. It never calls a `wmeshd`
service method or changes an RF, network, bridge, DHCP or UCI setting. Its
default action is a JSON dry run; `--execute` is hard disabled pending
independent review of the local timer and boot cleanup.

The proposed live sequence is: verify the unique service and trial marker are
absent; record boot ID and production file hashes; start a 180-second staging
watchdog before creating any token-scoped `/tmp` files; stage the exact guard
and helper in `/tmp`; arm a 60-second detached router-local timer; register one
`/bin/sleep 20` dummy instance; verify its verbose ubus readback; delete it;
submit a delayed registration through the staged process-group helper; capture the late
readback; delete the dummy instance; then submit another registration after
16 seconds while a ten-second `fence-absent` runs. The first registration at
three seconds must fail the fence, and the after-window registration must
show why a finite readback cannot prove arbitrary future absence. The guard
then verifies the service absent, disables its boot hook and removes its
owned state, script and tmpfs files. A host session loss **after arm** leaves
the local timer responsible for deletion. A host loss before arm leaves only
token-scoped tmpfs files, which the staging watchdog removes at 180 seconds.
Arm requires at least 70 seconds of staging watchdog time remaining.
The trial does not write `/root`, `/etc`, or `/etc/rc.d`. On both target T2s,
`/proc/mounts` reports `/tmp` as tmpfs. On reboot the tmpfs files and procd's
runtime dummy definition disappear; no boot hook is installed.
Every host service set/delete goes through the token-scoped router guard under
the same `flock` as cleanup. The guard checks the active marker, deadline,
disarming state and live watcher before calling ubus. A host that resumes
after the timer has cleaned up cannot register a late dummy service. The
180-second staging watchdog also invokes guard cleanup if the trial is still
active, covering a dead 60-second watcher.
The helper writes an atomic owner completion receipt before removing its
process-group record. Cleanup accepts a pending action with no group only
when its saved launch owner matches that receipt exactly; a missing or stale
receipt keeps the guard armed and fails closed.
If the helper fails before recording either a group or completion receipt,
`late.pending` remains empty and automatic cleanup deliberately stops before
disarming. Manual recovery is limited to this exact token: inspect `/proc`
for any still-running helper or delayed script referencing its tmpfs path,
terminate and wait for those exact processes if present, delete only
`cameshd-procd-trial-<token>` through ubus, verify its verbose list is `{}`,
then remove only `/tmp/cameshd-procd-dummy-<token>`. An operator must not
remove the marker while an action's process identity is uncertain.
The late action records its boot/PID/PGID/start-time owner before returning.
Cleanup serializes with the launcher, cancels and waits for that group, then
deletes the dummy service and verifies absence before disarming. The host
captures pre/post production procd PID and executable, digests of the full
command, environment and respawn configuration, and read-only route, radio
and overlay probes.
The route, radio and overlay text is captured as evidence but is not an exact
source-bound connectivity gate yet; the root's route to `10.255.255.38` is
its local route. This limits what the dummy trial can qualify even if its
procd fault sequence passes.
All captured readbacks and
cleanup results are written as timestamped JSON evidence.

The local fake-ubus tests cover existing-service refusal, token ownership,
host-loss timer cleanup, simulated reboot cleanup, watcher death, owned-file removal and
dry-run execution gating. A separate Linux helper test proves a within-window
dummy registration fails `fence-absent` and an after-window registration can
arrive after it returns. These tests do not prove how actual QSDK procd orders concurrent ubus
requests, whether its dummy instance reaches the expected running state, or
the behavior of an action arriving after the 60-second timer. The target
trial must retain the exact no-service readback after cleanup; any late
unexpected instance is a failed test and must be removed under the unique
token before proceeding. The [OpenWrt procd README](https://git.openwrt.org/project/procd/tree/README.md)
and [procd shell source](https://git.openwrt.org/openwrt/openwrt/tree/?path=package%2Fsystem%2Fprocd%2Ffiles%2Fprocd.sh)
describe the ubus service definitions and delete call this trial exercises.

This test is a procd lifecycle diagnostic, not proof of mesh forwarding or a
green light for the `cameshd` rollout. The live rollout stays disabled until
the actual target fault result and independent rollback review pass.

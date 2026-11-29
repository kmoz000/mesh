# Reversible QSDK dummy procd fault trial

`tools/t2-procd-dummy-trial.py` stages a disposable service named
`cameshd-procd-trial-<16-hex-token>` on one T2. It never calls a `wmeshd`
service method or changes an RF, network, bridge, DHCP or UCI setting. Its
default action is a JSON dry run; `--execute` is hard disabled pending
independent review of the local timer and boot cleanup.

The proposed live sequence is: verify the unique service and trial marker are
absent; record boot ID and production file hashes; stage exact cleanup scripts;
arm a 60-second detached router-local timer and S13 boot hook; register one
`/bin/sleep 20` dummy instance; verify its verbose ubus readback; delete it;
submit a delayed registration over a separate SSH session; capture the late
readback; delete the dummy instance; verify absent service, disarmed marker,
and unchanged production hashes. A host session loss leaves the local timer
and boot hook responsible for deletion. All captured readbacks and cleanup
results are written as timestamped JSON evidence.

The local fake-ubus tests cover existing-service refusal, token ownership,
host-loss timer cleanup, boot cleanup, watcher death and dry-run execution
gating. They do not prove how the actual QSDK procd orders concurrent ubus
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

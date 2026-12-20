# `cameshd` procd rollback fence

The staged `cameshd-guard-exec` helper now performs a ten-second read-only
procd fence after the rollback script restores `/etc/init.d/wmeshd`, removes
its owned `/usr/sbin/cameshd`, and restarts the old daemon. It calls
`ubus call service list '{"name":"wmeshd","verbose":true}'` repeatedly and
requires exactly one `wmeshd.instances.instance1` with `running=true`,
`command[0]=/usr/sbin/wmeshd`, and a PID whose `/proc/PID/exe` resolves to
that exact path. The guard records the pretrial verbose procd definition and
the fence compares the full command array, environment map and respawn
settings, allowing only the process PID to change. It scans `/proc` for a duplicate old daemon or a late
`/usr/sbin/cameshd` process. Any missing, malformed, changed or unresponsive
readback keeps the rollback marker and boot hook armed; it cannot commit or
disarm the trial.

The currently installed T2 procd readback on both routers has this shape:
root PID 1632 and relay PID 3946, each running the old `/usr/sbin/wmeshd`.
The root/relay readbacks were read-only. The target's `procd.sh` submits
definitions through foreground ubus calls; its restart path deletes the old
definition and sets the new one. The [OpenWrt procd README](https://git.openwrt.org/project/procd/tree/README.md)
describes service definitions and supervised instances, and the
[OpenWrt `procd.sh` source](https://git.openwrt.org/openwrt/openwrt/tree/?path=package%2Fsystem%2Fprocd%2Ffiles%2Fprocd.sh)
defines the ubus calls. A shell restart return code alone is not a service
identity proof.

Linux tests use a dummy ubus executable and a synthetic `/proc` tree. They
accept a stable old instance, reject missing or duplicate instances and
changed command arguments, environment or respawn settings, and
reject a queued late registration that changes the desired command to
`cameshd` during the fence. Another test launches an out-of-group delayed
dummy action: process-group cancellation stops its parent, while the late
action still changes the fake procd state; the fence detects it. This is a
fault lab, not a QSDK hardware result or proof that an arbitrary action
cannot arrive after the ten-second observation window.

**Live rollout remains disabled.** A target-specific dummy service fault
trial must verify real QSDK procd behavior under an interrupted `set` and
late child, show the old desired command and process executable remain stable
through the rollback window, and leave the production `wmeshd` service
untouched. Independent review must pass before the host driver can enable
`--execute` or this candidate is installed on either T2.

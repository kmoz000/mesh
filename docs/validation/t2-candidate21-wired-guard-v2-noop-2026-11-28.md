# Candidate21 wired guard: unchanged rollback verification

The v2 guard now compares saved files, the original boot and interface
identities, isolated/down `eth1`, absence of a dedicated station, and exact
IPv4 address and route snapshots before rollback. An unchanged trial marks
itself rolled back and disarms the timer and S14 boot hook without touching
network or mesh services. Changed trials retain the full recovery path.

The disposable OpenWrt ARM64 VM passed nine cases in
[the VM result](evidence/wired-noop/t2-wired-client-guard-v2-vm-noop-2026-11-28.txt). Both root and relay
unchanged rehearsals recorded `rollback_mode=noop`, zero calls to stubbed
`network`, `dnsmasq`, `wmeshd`, and root AP services, and removed their timer
and boot hooks. Bridge/UCI mutations, duplicate address and dual-uplink
watchdog triggers, early boot recovery, unowned station quarantine, and the
abandoned 60-second timer also passed.

The exact script SHA-256 `0654923cc0727c2f8116733cae5db619c39ae6771a92502e005501914e0853ef`
was staged on the root T2. A single no-client rehearsal from the relay's
independent Ethernet SSH session (`192.168.24.252` to `192.168.24.250`)
ran from 2026-11-28 18:39:00 to 18:39:03 UTC. The 60-second watchdog armed,
then `rollback_mode=noop` and `rehearsal_passed=yes` were reported. The
active marker, boot hook, and timer PID were absent afterward. IPv4 addresses
and routes exactly matched their guard snapshots; `wmeshd` PID 2289 and
`dnsmasq` PID 2028 were unchanged. The root's `10.98.98.1` to relay
`10.98.98.2` 100 ms probe had 200/200 replies before the rehearsal and
300/300 replies in a trace spanning 18:38:48 to 18:39:18 UTC. A post-trial
three-packet ping also succeeded. Source traces are in
[the root rehearsal evidence](evidence/wired-noop/).

An initial `eth0` to relay `eth0` ICMP trace had 0/300 replies because
that destination did not answer an ordinary ping at rest; it provides no
traffic result for this trial. The live no-op trace proves the fast path was
taken, while the VM service stubs verify that this path makes no service
calls. A real changed-config rollback still performs a global network reload;
its previously observed roughly 39.9-second disruption remains a separate
physical fault and release gate. No relay rehearsal or physical fault was
run as part of this verification.

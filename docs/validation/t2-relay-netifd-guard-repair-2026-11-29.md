# Relay netifd maintenance guard repair

The [29 November reconciliation trial](t2-relay-netifd-reconcile-2026-11-29.md)
showed two guard defects: BusyBox rejected `sleep 0.1` in the start readiness
loop, and automatic rollback aborted while QSDK temporarily removed
`br-lan`. The old attempted script is retained as evidence and must not be
reused. `ifdown lan; ifup lan` also restarted Wi-Fi VIFs and failed its
maintenance safety gate.

The replacement [maintenance guard](../../tools/t2-relay-netifd-maintenance-guard.sh)
guards a separately reviewed relay-only operation. It does not call `ifdown`,
`ifup`, `wifi`, or change UCI. `arm` snapshots exact network/DHCP/daemon
hashes, boot and interface identities, requires the existing `.2` address
and source-bound radio/management routes, and starts a detached router-local
watcher plus early boot hook. Its readiness loop uses integer `sleep 1`,
which BusyBox supports. `verify` additionally requires netifd to report
`.2`; `commit` is unavailable if the watcher observed interface, route,
configuration, boot, or daemon drift.

When rollback begins, the guard atomically changes its **active** marker to
**pending** before touching the bridge. If `br-lan` is absent, it records
`bridge_absent`, retries once per second for up to 180 further seconds, and
retains the pending record and boot hook if the bridge never returns. A boot
hook launches a new watcher, discarding an old PID that could have been reused
after reboot. When the bridge returns, rollback removes stale `.1` before
ensuring `.2`; this handles Linux deleting a same-prefix secondary address
with its primary. It refuses any unexpected third IPv4 address, and clears
pending and hook only after exact `.2`, unchanged config/daemon hashes, and
both source-bound routes are verified. An unresolved pending record is an
explicit recovery state; it cannot be mistaken for a committed trial.

Six mocked tests cover absent bridge followed by recovery, autonomous watcher
retry, same-prefix primary deletion, clean commit, boot rearm, config drift,
and unexpected address refusal. Host `sh -n` and BusyBox 1.36 `sh -n` pass.
The helper has **not** been deployed or run
on either T2, and it does not make the failed `ifdown/ifup` method safe.
Before a live operation, the guard itself needs a short guarded dry run on
the exact BusyBox firmware and an independently reachable recovery path.

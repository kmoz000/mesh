# Pilot host and 18-arm ramp: source-only wiring plan

Status: `LIVE_ADMISSION=False` in the pilot host **and** ramp. No T2 contact or traffic is authorized by this plan. The new pure `t2_matched_pilot_guard_adapter.py` parses checked `ubus -S` service JSON and `/proc/PID/stat`, then binds the result to the qualified guard contract. It has no SSH or mutation path. The existing host (`f461ea8e…`) and ramp (`d51f150f…`, with `HOST_SHA=f461ea8e…`) are unchanged in this branch.

## Minimal host lifecycle diff after source review

1. Keep immutable SHA pins for guard/init/UDP/RTT, host keys, readback and analyzer. Before any arm, record each device boot, interface ifindices, exact default routes, bridge masters, three health callbacks and the guard's absent service/state.
2. On `arm_role`, retain cleanup intent before the remote arm call, then parse `matched_service=armed deadline=…`. Fetch `watch.initial` and `watch.ready` as root-owned mode-0600 files and take one checked `ubus -S call service list {"name":…}` plus `/proc/PID/stat` snapshot. Pass raw outputs to `bind_active_snapshot`. The procd instance command must exactly be `/bin/sh <stage>/guard.sh watch <role> <trial>`.
3. Across each arm, prelaunch, idle/load/post window and cleanup, record all three health callbacks: root WAN/6GHz, .39 primary and root→.51 wired. Require two good samples, ≤7s host-monotonic age, live monitor and no latched failure. A failed callback makes the arm inconclusive while exact guard stop/verify/disarm still runs.
4. On procd respawn, archive the old and new raw service/proc/receipt snapshots; require the prior exact PID/start exit **at that boundary**. Sparse SSH polls cannot prove an unobserved intermediate generation. The guard needs a root-owned append-only generation ledger or an equivalent procd event receipt before this host wiring can be live-admissible. The disposable VM proves A→B→C parsing, but does not supply that live ledger.
5. In `finally`, call guard stop→verify→disarm over independently checked wired SSH, fetch all root/relay child receipts for the role/arm set and watcher initial/pre/post receipts, check the append-only generation ledger and every exact PID/start exit, procd `{}`, active/quarantine absent and stopped/disarmed present. Archive raw and parsed receipts before stage retire. Keep all three health monitors running through cleanup and after readback.
6. Bind host result to a machine-readable guard-contract receipt containing the exact source hashes, trial/boot/role/arm, raw archive hashes, generation count, terminal proof and three monitor outcome; any absent field is inconclusive. Do not infer management safety from a parser boolean alone.

## ABI/CPU boundary

The source engineer's proposed 5s `.38/.51` no-load snapshot pins boot, shell PID/starttime, monotonic interval, CPU counters, ambient daemon/procd/ubusd usage, interfaces/routes and tool paths. Local `readelf` verifies the static AArch64 artifacts. This is an **ambient baseline**, not execution or ABI proof for the UDP/RTT binaries. The contract's binary runtime/CPU gate therefore remains unsatisfied until an independently reviewed, bounded no-traffic binary invocation produces exact boot/PID/start, exit, CPU tick, output and elapsed receipts on each T2. No binary execution is included in this source task.

## Ramp handoff and first admission

The 18-arm ramp currently has no live `run_arm` or health-probe implementation. After a separately reviewed host wiring patch, update its `HOST_SHA` to the exact host source and make `validate_arm` require the guard-contract receipt and all three final monitor results in addition to existing UDP/RTT thresholds. The first prospective admission is **one** 5-Mb/s A arm with independent wired rescue and the same cleanup/receipt gates; success would qualify only that arm. B and C at 5 Mb/s, then the 18-arm rate schedule, require separate gates. Washout stays ≥20s with five direct idle health probes and no namespace replay. Any failure stops the schedule without replay.

## Next tests

- Pure adapter tests: exact A→B binding, missing B, wrong procd PID/command, malformed/unreadable `/proc`, stale/latched health and terminal child omission.
- Disposable procd VM: introduce a durable generation ledger, force A→B→C, SIGKILL at registration/cleanup, check host parser against independent raw snapshots and prove no surviving child/service; mutation removes B and must fail closed.
- Hosted pure 18-arm ramp test: synthetic unique trial receipts and final guard/health contract for all 18; mutate one arm's terminal receipt and one washout callback and prove immediate abort/no later arm.

No live pin flip until these tests, independent reviewer signoff, and T2 ABI/CPU receipts exist.

# Relay .51 dual-radio trial: fresh readback and host sequence

**Status: NO-GO for staging or fault injection pending live runner review.**
This document records read-only observations and the proposed one-shot host
sequence. The narrow policy-parser correction passed disposable OpenWrt
[run 47517881850](https://github.com/kmoz000/mesh/actions/runs/47517881850)
with eight exact fault markers; it has not been staged or run on .51.

## Read-only admission snapshot, 5 December ~12:00 UTC

The Mac authenticated to `.51` over the independent final Ethernet hop
through `.38`; `.51` reported
`SSH_CONNECTION=192.168.24.250 … 192.168.24.245 22001` and boot ID
`93863bf9-8cc2-4707-9277-6dede153739b`. Root→`.51` eth5 SSH works
without the temporary .51→root eth0 INPUT rule. The primary init/helper
SHA-256 values match the actor pins, and procd `wmesh-wifi-primary`
instance1 was running PID 23791 with command
`/usr/libexec/wmesh-wifi-primary`. The 5 GHz route/address, association
and guard owner markers existed; `wmbhsta1` reported `COMPLETED`, BSSID
`06:03:7f:12:37:37`, 5745 MHz. All three uplinks had no bridge master.

Defaults were exactly metric 100 `wmbhsta0`, metric 300 `wmbhsta1`, and
metric 500 eth5. The Wantastic endpoint `172.239.44.171` selected 6 GHz
with source `10.98.99.2`. Wantasticd reported `running`,
`device_running`, and `hub_reachable` true with a 14-second handshake age.
`tcpdump 4.9.3` is installed on `.51`; no capture was started. The .51
OUTPUT chain SHA-256 was
`7bcdde85dbc5d724b1639121fea4b1ac1a520899cebdab12d542423d281f484f`.

**Resolved source parser mismatch:** live `ip -4 rule show` printed the ordinary local,
main and default rules with trailing spaces. Live `ip -6 rule show`
printed only local and main, also with trailing spaces. Actor SHA
`5fd328e7…` required no trailing spaces and an IPv6 default rule, so
it would have rejected this healthy device. Corrected actor
`e4af1064…` checks both reads, strips trailing blanks, accepts only the
exact observed ordered v4/v6 lines and rejects extras. Its fixture tested
positive, extra-rule and read-error cases in the hosted rerun. Fresh live
preflight must still confirm the exact same device policy before staging.

The Mac's route to `.51` overlay `10.255.255.51` uses its own `utun1`;
the Mac's route to the public Wantastic endpoint uses `en0` via
`10.10.23.1`. This supports the Mac as an off-mesh SSH origin. A new
session with SSH multiplexing disabled is still required *during* the
fault; the preflight route lookup is not that proof.

## Proposed one-shot host runner sequence

The host runner must own only the exact trial attempt, keep raw UTC and
monotonic timestamps, and never automatically replay. Its cleanup runs
from `finally` and is backed by the device-local procd watcher. No route,
bridge, radio, IP address or power write is allowed from the host runner.

1. Require fresh `.38`, `.39`, `.51` boot/owner/route/bridge/firewall
   readbacks; exact source hashes; `ip -4/-6 rule show`, referenced route
   tables and mark inspection; no prior tag/state; .51 OUTPUT baseline.
   Confirm the Mac overlay origin and a new pinned root→`.51` eth5 SSH
   session. Start independent root WAN/6 GHz and `.39` health monitoring.
2. Stage reviewed actor/init only into a new root-owned 0700 .51 `/tmp`
   directory, prove no symlink and exact local/remote hashes. Do not
   enable init at boot. Run actor `preflight`, then `arm`; require procd
   instance command/PID/starttime to match `watch.ready` and the boot ID.
   Check ample arm time remains before `inject`.
3. `inject` exactly once. The local watcher removes both probe DROPs at
   its 15-second monotonic deadline. The host polls for both tagged packet
   counters, metrics 100/300 withdrawn, metric 500 present, and endpoint
   lookup via eth5 source `.245`. While rules are active, initiate a new
   Mac→`.51` overlay SSH with `ControlMaster=no`/`ControlPath=none` and a
   strict connection timeout. Read Wantasticd handshake timestamp,
   reachability and byte deltas, plus root wired SSH and root/.39 health.
   A handshake may not renew in 15 seconds; classify that as inconclusive
   without extending the fault or injecting again.
4. In all outcomes, request `stop` over independent wired SSH, then poll
   actor `verify`. Require both tags absent, all four child receipts quiet,
   exact OUTPUT baseline, no quarantine, metric 100/300/500 restored with
   primary selected, no bridge master, and a fresh wired SSH. Only then
   stop the ephemeral init, wait for exact procd instance and watcher
   PID/starttime to disappear, and retain receipts for audit. If SSH is
   lost, the device watcher remains the cleanup owner; the host marks the
   run inconclusive and uses the separately proven wired rescue path.

If a separately reviewed bounded read-only eth5 capture is armed before
injection and proves actual UDP to/from `172.239.44.171:51820` during
the new overlay SSH, report direct underlay attribution. Without it,
report route selection plus fresh session as an **inference**, not packet
proof. The first run should not add capture machinery solely to make a
stronger claim; it may safely yield an inconclusive transport result.

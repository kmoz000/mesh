# Candidate21 wired/client rollback guard, VM rehearsal

`tools/t2-wired-client-guard-v2.sh` and its S14 boot hook are prepared for a
future physical eth1-to-eth1, relay eth5-client trial. They have **not** been
installed or run on either T2. The guard does not activate wired failover,
attach a bridge port, change UCI, or take `eth0` down. A trial operator must
make each change separately after both router-local guards are armed.

The `start` action requires exact candidate21 ELF SHA-256
`699a033b2d48ae82d8534aa7fa271318a1b410e9e7643211c624935eaa86c73c`
on the selected router, Ethernet SSH from its peer, `eth0` carrier and default
route, isolated/down `eth1`, no prior `wmbhsta1`, and no pending UCI changes.
It snapshots `/etc/config/{wmesh,network,dhcp,wireless}`, the daemon and
service/AP payloads, the boot ID, port identities, addresses, routes, and
daemon/DHCP process state with SHA-256 checks. The S14 boot hook and detached
timer are armed before the command returns.

`rollback` detaches `eth1` and, on the relay, both `wmbhsta1` and
`wmbhsta0` before restoring configuration. A temporary `wmbhsta1` must be
registered while unbridged with its exact station-guard script, trial ID,
file hash, and interface index. The station guard performs its own
identity-checked removal. If ownership is missing or differs, the wired
guard leaves the station unbridged, reports a quarantined rollback, and keeps
the boot marker for manual recovery. A successful rollback restores the
saved files, reloads network and DHCP, restarts the appropriate mesh and AP
services, verifies hashes and baseline port state, then disarms timer and
boot hooks. The relay can arm only when exactly one `10.98.98.2/30` exists on
the original `wmbhsta0`; registering the temporary station also requires
that condition. The local watchdog checks for duplicate `10.98.98.2/30`
addresses or simultaneous `eth1` and `wmbhsta1` membership in relay
`br-lan` every second, and rolls back immediately if either appears. It
never migrates the address itself. `rehearse` arms and rolls back without
trial changes.

## Planned no-client device rehearsal

Stage the reviewed guard and boot helper at their exact `/root/` paths on
both routers after installing candidate21 on the relay. From independent
Ethernet SSH, use a fresh ID on each router:

```sh
sh /root/t2-wired-client-guard-v2.sh rehearse root /root/wmeshd-wired-client-v2-rootdry1
sh /root/t2-wired-client-guard-v2.sh rehearse relay /root/wmeshd-wired-client-v2-relaydry1
```

After both rehearsals, `start` a fresh 600-second guard on each router.
Once the guarded temporary `wmbhsta1` is associated and still unbridged,
register its exact station-helper path and trial ID with the relay guard.
The trial operator may then change UCI and bridge membership under the
separate radio and link guards. End by calling `rollback` on relay, then
root, and verify the original 6 GHz and Ethernet baselines. This helper
does not commit trial configuration.

## Disposable OpenWrt ARM64 VM result

The exact candidate21 ELF was staged in a disposable OpenWrt 24.10.4 ARM64
VM. A separate network namespace with `eth0`, `eth1`, `br-lan`, and an owned
trial `wmbhsta1` isolated every network mutation from VM SSH. Service calls
were stubbed, while OpenWrt UCI and the real S14 enable/disable mechanism
were exercised. The VM fixture restored its original files after each run.
The saved result is `build/t2-wired-client-guard-v2-vm-2026-11-28.txt`.

- Root no-client `rehearse`: baseline restored and both guards disarmed.
- Root bridge/UCI mutation: `eth1` detached, config hashes restored.
- Relay bridge/UCI mutation: both uplinks detached and the registered
  temporary station removed by its guard.
- Simulated early-boot rollback: saved configuration restored and the boot
  marker disarmed before service restart.
- A deliberately duplicated relay `10.98.98.2/30` on trial `eth1` triggered
  immediate router-local rollback; only the original address remained.
- Simultaneous relay `eth1` and `wmbhsta1` bridge membership triggered
  immediate rollback, with both ports detached and the owned station removed.
- An unregistered `wmbhsta1` was detached and quarantined without deletion;
  its boot marker remained until explicit owner removal and a second
  successful rollback.
- Abandoned trial: the detached 60-second local timer restored the root
  baseline and disarmed the boot hook without an operator command.

This VM result tests rollback ordering and file/port restoration. It does
not prove the QSDK driver safely removes a live `wmbhsta1`, relay DHCP passes
to a physical client, or wired failover meets the 5-second target. Before a
client/cable fault, run a no-client T2 rehearsal with the exact helper under
independent `eth0` access, then verify boot rollback in a disposable VM with
the production service files. The full client and ten-cycle fault gate remains
open as described in
[the candidate21 readiness record](t2-candidate21-wired-client-readiness-2026-11-27.md).

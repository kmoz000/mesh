# T2 native four-address wired failover, 29 November 2026

## Exact hardware fixture

Two live T2 routers provided an independent, guarded 5 GHz Multi-AP/WDS
backhaul between a disposable root `ath4` BSS and relay `csta88`. The root
hostapd driver created its dynamic `ath4.sta1` AP/VLAN port. A separate VLAN
4091 over the physical Ethernet connected the same isolated root and relay
test bridges. A network namespace behind the relay used client address
`198.18.88.3/29` and distinct MAC `02:ca:fe:88:00:03` to connect to the
root's existing TCP/5201 listener at `198.18.88.1`. On the relay, the
production `internal/uplink.Manager` was exercised through its `uplink-lab`
wrapper with `-wired eth0.4091 -mesh csta88 -bridge cab88
-health-target 198.18.88.1 -log-health`. Both uplink ports began detached;
Manager alone selected the bridge uplink. Root isolated its WDS and VLAN
ports to avoid a parallel bridge loop.

`iw dev csta88 info` showed managed, wiphy 2, `4addr: on`; an independently
built daemon handoff verifier returned `mesh=csta88 ifindex=182 phy=2
fouraddr=true`. The relay health probe saw the root over the VLAN while
`eth0.4091` carrier stayed `1`. Each root fault detached **only** the root's
disposable VLAN bridge port for 2 seconds, then restored it for 3 seconds.
Ethernet carrier, production routes, stock APs, the 6 GHz backhaul, and UCI
configuration remained in place. This is injected path loss with carrier up,
not physical cable removal.

## Completed ten-cycle run

A source-bound TCP connect probe ran for 120 seconds at 100 ms intervals,
using an 80 ms per-attempt timeout. The root started its ten fault/restore
cycles after a successful client baseline. Manager logged 10 selections of
`csta88` during the ten health failures and 10 returns to `eth0.4091` after
restoration. Root's exact per-port packet captures independently found
matched client-source TCP SYN/SYN-ACK pairs on `ath4.sta1` during **every**
strict detached interval: `6, 7, 4, 6, 4, 6, 9, 6, 9, 6` by cycle. No VLAN
SYN-ACK was seen in those intervals. Restored VLAN intervals carried
`12, 13, 10, 14, 10, 13, 9, 12, 9, 13` matched pairs. The root's FDB moved
the distinct client MAC from the WDS port to the VLAN on every return.

Of 1,200 attempted connections, 1,048 connected and 152 timed out. The
longest failure streak was 17 attempts (1.7 seconds nominal); the largest
time between successful attempts was **1.799 seconds** (sequence 310 to
328). All final 100 attempts succeeded after the tenth return. The
measured worst interruption is below the 5-second target. This measures
short TCP connection continuity for a virtual downstream client; it does
not measure uninterrupted bulk transfers or a physical consumer client.

An earlier 60-second probe had 600 attempts, 445 passed and 155 timed out;
it ended during the tenth transition, leaving that client receipt incomplete.
We retained it as a failed measurement design rather than counting the
truncated tenth cycle as a success. Its raw data is alongside the completed
run.

## Restoration and scope

The relay explicitly removed `eth0.4091`, `csta88`, `cab88`, and the test
namespace, and returned `ath1` to 5580 MHz/80 MHz. `eth0` carrier stayed
`1`; the management route remained through `wantastic0` and primary 6 GHz
backhaul through `wmbhsta0`. The boot ID and `/etc/config/wireless` hash
matched preflight. Root independently guarded and restored its test AP,
bridge, VLAN port, and address. The full relay Manager logs, 100 ms probe
CSV, and relay restoration proof are in
[`evidence/t2-native4-manager-2026-11-29/`](evidence/t2-native4-manager-2026-11-29/).
Root packet traces and phase receipts are recorded in its paired validation
artifact.

This qualifies the deterministic Manager's wired-health-driven client path
switch on these two T2s over a native four-address Multi-AP/WDS radio link.
It does not establish automatic production LAN deployment, roaming between
independent parents, multi-link single-link survival, or uncapped throughput.

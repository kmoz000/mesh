# T2 isolated production wired Manager trial, 29 November 2026

## Scope and safety

The relay executed the actual `internal/uplink.Manager` code from source
`00ca5bd` using `tools/uplink-lab/main.go` as a thin 500 ms tick harness.
The ARM64 binary SHA-256 was
`c286bf322c2e2db9a421a30e49649a50cf255a49a9ee286e7b4d6354feb5e8e5`.
The production service and its default routes were untouched. Both T2s
created owned `eth0.4091` VLAN and `cag90` GRETAP interfaces with an isolated
`cab90` test bridge. Root bridge address was `198.18.90.1/29`, relay bridge
`198.18.90.2/29`, and a separate relay veth client in network namespace
`caclient90` used `198.18.90.3/29`. The tunnel used the existing real 6 GHz
single-link IP underlay `10.98.98.1↔10.98.98.2`. Each router used a local
watchdog before staging; GRE INPUT exceptions were scoped to those exact
underlay peers and interfaces. No production RF, Ethernet base link,
management route, client AP or wireless config was changed.

The relay VLAN had carrier `1` and resolved root `.90.1` to
`02:bf:e2:58:56:bd` over tagged Ethernet before the fault. The separate
client namespace made three successful TCP connections to root `.90.1:5201`
before the continuous test. Root's existing TCP/5201 listener and policy
served the endpoint; ICMP to `.90.1` was blocked by root INPUT policy and was
not used as a pass signal.

## Carrier-up fault and measured result

The first continuous stream made 400 TCP connection attempts at 100 ms
spacing from the client namespace. Root detached only its owned VLAN port
from `cab90` for approximately 3 seconds at 22:28:55–22:28:58 UTC. Both
physical and VLAN carrier stayed `1`. The relay Manager changed its selected
bridge port to `cag90` at 22:28:57.208 and back to `eth0.4091` at
22:29:00.652. Root GRETAP counters during the fault changed RX 68→148 and
TX 16→61. Root captured the client's `198.18.90.3:38459` SYN to
`198.18.90.1:5201` and the SYN-ACK on `cag90` at 22:28:57.292 UTC.

The stream recorded **383/400 successes**, one burst of 16 failed attempts
with **1.610 s** from first failed attempt to next success, and one separate
100 ms failed attempt. The first and last samples succeeded. The stream
and Manager trace are in
[`evidence/t2-wired-manager-2026-11-29/`](evidence/t2-wired-manager-2026-11-29/).
The trace has no reconcile errors and shows one radio and one wired
selection during this client-bearing cycle.

Later scoped root faults at about 22:29:27 and 22:29:53 changed the
Manager selection, but neither overlapped the second client stream
(22:29:33.913–22:29:51.813; 180/180 successes). They are **not** counted as
additional client-forwarding cycles. Root's separate capture showed no
payload on its GRETAP port during those strict fault intervals.

## Cleanup and limit

Relay cleanup removed `cab90`, `cag90`, `eth0.4091`, `caclient90`, all owned
addresses, its exact GRE INPUT rule, binaries, and timer. The relay boot ID
remained `ca6c9a17-1b59-4e82-9844-dee69d2c5a70`; `eth0` carrier remained
`1`, management route to `10.255.255.38` stayed on `wantastic0`, and the
`10.98.98.1` underlay route stayed on `wmbhsta0`. Root independently removed
its corresponding owned links/rule and reported the unchanged production
boot/config baseline and a 1/1 6 GHz fallback probe at 1.976 ms.

This qualifies **one isolated client-bearing production Manager handoff**
over a real 6 GHz IP tunnel within the 5-second interruption target. GRETAP
encapsulates Ethernet over the existing three-address Wi-Fi association;
this result does not qualify native four-address Wi-Fi bridging, physical
cable failover, ordinary client DHCP/roaming, or full service health beyond
the configured ARP target.

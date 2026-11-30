# T2 wired failover: live inventory and next qualifying trial

**Update later on 29 November:** the [guarded LAN qualification](t2-relay-unique-lan-trial-2026-11-29.md)
persisted a unique relay `192.168.200.2/24` and a local DHCP pool that
excludes `.2`. The inventory below records the earlier state. The cable,
four-address bridge and real-client forwarding gates remain open.
The older candidate21 wired-client guard assumes relay `.1` as its baseline
and must be revised and revalidated against the new `.2` state before use.
Relay DHCP remains enabled for its isolated client LAN; disable it only as
part of a verified root-DHCP handoff before bridging the two LANs.

Read-only SSH inventory on 29 November 2026 UTC confirmed the following live
state. No address, bridge, radio, daemon, or port was changed for this check.

| Device | LAN bridge | LAN DHCP | Dedicated wired uplink | Client port |
|---|---|---|---|---|
| Root `.38` | `br-lan` has `192.168.200.1/24` and `10.98.98.1/30` | enabled | `eth1` DOWN, no carrier evidence | root `eth5` belongs to `br-service` |
| Relay `.39` | `br-lan` has `192.168.200.1/24`; only `ath3` is attached | enabled | `eth1` DOWN, no carrier evidence | `eth5` has NO-CARRIER and belongs to `br-wired` |

The relay's routed `wmbhsta0` is on `10.98.98.2/30`, outside `br-lan`. A live
read-only ARP preflight on that station detected the duplicate
`192.168.200.1` upstream. The current route and bridge state therefore cannot
qualify wired-to-mesh client forwarding. The acceptance test needs a physical
root-to-relay `eth1` link and a client on relay `eth5`; neither carrier is
present. Router-to-router ping or a virtual client cannot substitute for the
client-side 100 ms probe through both forwarding paths.

For the guarded trial, retain root `br-lan=192.168.200.1/24` as the sole LAN
gateway and DHCP authority. Stage relay `br-lan=192.168.200.2/24` with relay
IPv4 DHCP, IPv6 DHCP and RA disabled. Snapshot the original UCI files and
runtime addresses first, and arm the detached rollback/boot guard before
applying the change. Verify unique addresses from both routers and the
physical client before any bridge handoff. Do not move the existing
three-address `wmbhsta0` into the bridge. The trial requires a separately
associated four-address station, root WDS/Multi-AP authorization, and exactly
one of the relay's wired or wireless uplinks in `br-lan` at each event. The
[client readiness plan](t2-candidate21-wired-client-readiness-2026-11-27.md)
specifies the 5 GHz radio/channel and guarded rollback steps.

After the physical links and four-address path are verified, record the exact
binaries and configs, client DHCP lease and MAC forwarding, and source-bound
100 ms probes from the *physical client* to root `192.168.200.1` and an
endpoint beyond root. Run ten cable-loss/restoration cycles with independent
monotonic markers and preserve every probe and bridge membership sample. The
[production gates](t2-qualification-gates.md) require traffic to resume within
5 s each way without duplicate forwarding. The current inventory is a
preflight result, not a passing failover result.

# T2 cross-band MLO with the original fallback retained

This is a read-only design assessment, not an enabled or proven topology.
The proposed relay keeps QSDK's platform-owned `wmbhsta0` on `wifi2`/phy3,
associated to the root's 6595 MHz `wmbh0`, with the sole
`10.98.98.2/30` address and the existing routed fallback. MLO would use
`wifi1`/phy2 at 5745 MHz and `wifi3`/phy4 at 5955 MHz on both routers.
Thus no migration, deletion, or restoration of `wmbhsta0` is needed.

The root and relay live read-only sysfs inventory on 28 November reported
`mldphy_name=mld-phy0` for **all three** `wifi1`, `wifi2`, and `wifi3` radios.
This clears the first cross-band parent compatibility check. It does not
prove that QSDK permits a 5 GHz MLO link, a link VIF alongside the stock AP,
or a root MLO AP BSS alongside `wmbh1` on the same radio. Run
`tools/t2-crossband-mlo-preflight.sh` on each router to recheck the parent
after any firmware or boot change. Its result `capability_candidate_only`
must not be treated as an association or forwarding result.

## Proposed disjoint settings

Keep relay `backhaul_radio=wifi2`, `backhaul_sta_if=wmbhsta0`,
`backhaul_freq=6595`, `backhaul_route_addr=10.98.98.2/30`, and the Ethernet
default route. For a bounded candidate21 trial only, set
`backhaul_mlo_radios=wifi1,wifi3`,
`backhaul_mlo_freqs=5745,5955`, and `backhaul_mlo_ssid=wmesh-mlo`.
The root MLO AP would have link IDs **1 and 3** and matching link channels.
Do not reuse the saved `wifi2,wifi3` BSS configs or guards: those carry link
IDs 2 and 3 and the wrong 6595 MHz link. Existing daemon code enumerates
the configured MLO radios and its nl80211 guard refuses any *managed
station* on those link radios; the retained `wmbhsta0` is on disjoint phy3.

The 5 GHz root `wmbh1` AP and relay stock `ath1` AP can share wifi1's 149/80
channel only if QSDK's interface combinations and hostapd accept the extra
MLO BSS/link VIF. The earlier 5 GHz Multi-AP trial proved an ordinary
four-address station beside relay `ath1`; it did not prove MLO coexistence.
The relay stock `wifi1` must first move from 116/80 to 149/80 under its
channel watchdog, with zero active clients and independent Ethernet access.

## Guarded proof order

1. Inventory both routers again: MLD parent, exact daemon/boot IDs, radio
   channels, stock AP clients, route/address owners, bridges, and Ethernet
   management. Keep a continuous 100 ms probe on the original 6 GHz path.
2. Create a **new** root-local timer and boot guard for the 1+3 BSS pair.
   It must snapshot exact hostapd files, UCI, netdev ifindices, and stock AP
   state; arm rollback before any AP change. Never delete an existing MLD
   netdev, because QSDK has rebooted during that operation. Initially test
   BSS-only with owned, retained VIFs and no relay MLO attempt.
3. Verify root 5745 and 5955 MHz MLO beacons, Multi-Link element, link IDs
   1 and 3, and unchanged 6 GHz traffic. If QSDK rejects the 5 GHz BSS or
   alters a stock AP, let the guard restore and stop.
4. On relay, use candidate21 under its independent daemon/config rollback.
   Verify the single `10.98.98.2/30` stays on `wmbhsta0`; never move it to
   an MLO link manually. Require both station links `COMPLETED`, connected
   `iw` state, positive frequencies, AP authorization, and positive TX/RX
   data-packet deltas on **both** links in the same bounded interval.
5. Only after a forwarding baseline and retained fallback are proven may a
   separate guarded survivor fault be attempted. Stop after any duplicate
   address, ambiguous route, lost Ethernet path, stock AP disruption, or
   missing 6 GHz probe. Restore trial BSSes/config and recheck the original
   station, route, and traffic.

## Why the earlier migration guard remains blocked

The 5 GHz fallback migration design requires removing QSDK's platform-owned
`wmbhsta0` to free phy3. Existing scripts restore daemon/UCI snapshots or
remove a *newly created* 5 GHz station, but none proves exact local
recreation of a deliberately removed `wmbhsta0` supplicant/vdev. A prior
normal reboot restored the persisted 6 GHz fallback; that does not prove a
timer rollback can recreate it during a live trial. Therefore no destructive
migration helper is provided or safe to deploy from this evidence.

### Moving a single service between preprovisioned stations

With `backhaul_route_service=1` and `backhaul_route_scope=service`, the agent derives the destination from the IPv4 address in `backhaul_route_service_target`. It adopts the operator-provisioned main-table /32 route to that destination and the dedicated address on its selected station. The Ethernet management default stays on its own interface. The existing `default` scope continues to manage a default route.

Each station needs an independent source address and route to the same TCP endpoint for service verification. Use disjoint source subnets so that moving the dedicated address preserves these paths. Configure `backhaul_route_primary_source` to enable a verified return after the primary recovers. The bounded `cameshd backhaul service-fallback` command selects the same routing scope with `-service-host-route`.

For automatic reauthorization of a primary that still reports a secured MLO association, configure the primary station's existing supplicant control socket, expected SSID and AP MLD address with `backhaul_route_primary_control`, `backhaul_route_primary_ssid` and `backhaul_route_primary_mld_address`. The repair worker uses the existing network profile and directs its reconnect to a cached member BSSID of the expected AP MLD. The worker requires an independently forwarding standby on a disjoint radio and a separate primary source for TCP verification. It keeps service on the standby during reassociation. The existing return checks decide when the primary can carry the service again.

### Using Ethernet as the primary for a TCP service

In the development branch, a relay can set `backhaul_route_wired_if` to an unbridged Ethernet port or VLAN over that port. Set `backhaul_route_scope=service`, leave `backhaul_route_mlo_if` empty, and set `backhaul_route_single_if` to the associated, unbridged Wi-Fi standby. The dedicated address, gateway and main-table service host route must already exist on the selected path. The standby needs a separate source address and policy route to the TCP endpoint. Give the wired path its own independent source address and route for automatic return.

The relay binds its health checks to the nominated device and source. A failed TCP service can trigger handoff while Ethernet still has carrier and the gateway answers ARP. Only the host route and its dedicated address move. The [OpenWrt fixture](../../tools/vlab/wired-service-agent.sh) shows the source routes, config variables, payload verification and management checks for an example deployment.

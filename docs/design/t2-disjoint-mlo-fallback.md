# T2 disjoint-radio MLO fallback experiment

This is an undeployed experiment. The production T2 relay currently uses
`wmbhsta0` on `wifi2`/phy3 at 6595 MHz as its routed fallback. MLO would use
`wifi2,wifi3`/phy3,phy4. The current station was created by QSDK and adopted
with `owned=false`, so the daemon intentionally refuses to tear it down for
MLO. This ownership gate is encountered before the fresh-scan gate. A manual
relay scan also missed `wmesh-mlo` at 6595 MHz, although an independent
5955 MHz capture saw root MLO beacons with a Multi-Link element and an RNR
entry for the 6595 MHz link. Fixing scan alone cannot promote the current
shared-radio configuration.

## Disjoint target

The root's opt-in 5 GHz Multi-AP AP is `wmbh1` on channel 149/5745 MHz,
BSSID `06:03:7f:12:41:41`. The guarded candidate21 trial proved 300/300
relay-to-root IP probes at 100 ms over a dedicated `wmbhsta1` four-address
station. Use that station on relay `wifi1`/phy2 as a routed fallback, while
MLO remains on `wifi2,wifi3`/phy3,phy4. Candidate21 already attempts MLO
without tearing down a disjoint single-link station or requiring its fresh
scan to see the MLO SSID. Its bounded join and two-minute retry retain the
single-link path on failure. This does not yet prove MLO association.

The intended relay UCI settings are:

```text
backhaul_ssid=wmesh-bh
backhaul_radio=wifi1
backhaul_sta_if=wmbhsta1
backhaul_freq=5745
backhaul_bssid=06:03:7f:12:41:41
backhaul_4addr=1
backhaul_multi_ap=1
backhaul_mlo_ssid=wmesh-mlo
backhaul_mlo_radios=wifi2,wifi3
backhaul_mlo_freqs=6595,5955
backhaul_route_addr=10.98.98.2/30
backhaul_route_gw=10.98.98.1
backhaul_route_metric=100
uplink_failover=0
```

The corresponding root 5 GHz settings are
`root_fallback_ap_enabled=1`, `root_fallback_ap_wds=1`, and
`root_fallback_ap_multi_ap=1`. Keep the 5 GHz station routed and out of
`br-lan` during this MLO experiment. The current service rejects combining
`uplink_failover=1` with MLO. The 5 GHz AP and relay wifi1 must both use
149/80; stock relay wifi1 is on 116/80.

## Required guarded transition

1. Keep independent Ethernet management on both T2s. Install the exact
   candidate21 relay archive under timer and boot rollback. Record both
   boot IDs, daemon/service hashes, UCI, interface ownership, bridge ports,
   routes, address owners, and a 100 ms external probe.
2. Enable the root 5 GHz Multi-AP AP and relay 149/80 radio under their
   existing local guards. Form only the temporary dedicated 5 GHz station;
   prove its SAE/4addr association and isolated `/30` traffic before moving
   the production backhaul address.
3. Under a new router-local migration guard, stop the old relay daemon,
   remove `10.98.98.2/30` from `wmbhsta0`, and release that platform-owned
   station from supplicant/phy3. A boot rollback must be able to restore the
   exact old station, address, UCI, and daemon if management or 5 GHz traffic
   fails. The old station cannot remain on phy3: QSDK cannot form an MLO link
   vdev on a radio already carrying another station.
4. Set the relay UCI values above and start candidate21. It may adopt the
   already associated `wmbhsta1` rather than delete it. The route manager
   must place the single `10.98.98.2/30` address on `wmbhsta1`; verify it is
   absent everywhere else, that Ethernet remains the preferred default,
   and that root and external client probes continue. Do not proceed if
   there is a duplicate address or ambiguous default route.
5. Enable root MLO BSSes only under their separate BSS guard. Observe the
   relay's bounded MLO Form attempt, per-link supplicant STATUS, and link
   counters. The 5 GHz fallback must keep forwarding throughout. Do not
   inject an AP link fault until both MLO station links are connected with
   nonzero frequencies and simultaneous positive traffic deltas.
6. Explicitly roll back the MLO BSSes and migration after evidence capture,
   restoring the original 6 GHz station and radio channel. Verify physical
   management, unique address, boot IDs, and traffic on the restored path.

The existing route manager only knows the configured single interface and
the MLD. It does **not** remove an address left on the old `wmbhsta0` when
the configured single interface changes to `wmbhsta1`. A dedicated
migration guard must handle that address before the daemon starts; merely
changing UCI could create duplicate `10.98.98.2/30` owners. The current
`t2-wired-trial-guard.sh` also targets `wmbhsta0` and is not suitable for
this transition.

This experiment adds a fail-closed nl80211 interface inventory before MLO
formation. It defers a join for two minutes if any other managed station
occupies an MLO link radio, including the leftover platform `wmbhsta0`.
It does not remove any interface or migrate addresses itself. The condition
is tested in software; QSDK's dump must be checked on the target before
enabling the new code.

# Native bridge MTU and full-size client traffic

The previous failover fixture forced a 1400-byte MTU on the relay's private bridge and VLAN. Its real Wi-Fi client used 1500. `tools/t2-native4-relay.sh` now derives the private link MTU from native Ethernet, requires a supported 1500-byte profile and checks the four-address station, bridge, VLAN and both ends of the client veth before traffic. This affects only the isolated test fixture.

In a fresh alpha.8 hardware pairing, the root confirmed 1500 on all native and endpoint links and TCP MSS 1460 in both directions. A real 2.4 GHz wireless client with a DHCP lease sent and received default-MSS TCP through both relay uplinks:

| Relay uplink | Client to server | Server to client |
| --- | ---: | ---: |
| Ethernet VLAN | 29.493 Mbps, 10 s | 29.826 Mbps, 10 s |
| Native 5 GHz four-address WDS | 29.691 Mbps, 10 s | 30.075 Mbps, 8 s |

These are receiver goodput values under the stock 30 Mbps QSDK per-peer TDMA limit, not a high-rate radio benchmark. Root port counters stayed exactly unchanged on Ethernet during the clean WDS upload and the dedicated WDS download. Both paths returned all nine full-size ICMP probes at 1,100, 1,400 and 1,472-byte payloads; the WDS capture included 1,514-byte Ethernet frames. An initial WDS download overlapped the timed wired return and is excluded from the clean WDS table. The root [report and receiver evidence](t2-production-air-client-mtu-root-2026-11-30.md) give bytes, elapsed times, retransmissions and captures. Relay [raw evidence](evidence/t2-native-mtu-1500-2026-11-30/relay-raw.tar.gz) includes agent/guard/lease logs and an independent `.3` wired default-MSS control run.

The root and relay restored the original stock channels, configuration digests, Ethernet carrier, 6 GHz management and daemon instances; all test interfaces, namespaces, sockets and credentials were removed.

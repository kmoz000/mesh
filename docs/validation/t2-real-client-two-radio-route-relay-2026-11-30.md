# Real 5 GHz client through the relay's existing 6 GHz backhaul

A root T2 acted as a separate 5 GHz wireless client in an isolated network namespace. Its source `198.18.88.5` connected to the relay's temporary 5745 MHz/80 MHz WPA3-SAE, PMF-required AP on `cab88`. The relay **routed** this test traffic out its existing `wmbhsta0` 6 GHz backhaul to a server bound to `10.98.98.1:5202` on the root. The root used one source-specific return rule for `.5` via the relay's 6 GHz address. This forms a physical root-client → relay-5 GHz → relay-6 GHz → root-server path between the two available routers. There was no GRE tunnel, NAT, bridge to the stock network, default-route change, or new 6 GHz transmission profile.

The relay applied four exact temporary FORWARD accept rules for `.5` ↔ `10.98.98.1`: TCP destination/source port 5202 and ICMP echo request/reply only on `cab88` ↔ `wmbhsta0`. A 180-second local watcher removed the rules. `ip_forward` and reverse-path filtering retained their original values. Both trial radios' 5 GHz TDMA caps were raised from the stock 30 to the documented 5000 Mbps envelope **before** fresh AP and station admission, with independent local rollback timers. The existing 6 GHz radio remained at its original 5000 Mbps TDMA cap. The relay's QSDK readback showed the actual associated 5 GHz peer and group at 5000, authorized with MFP, 2,402 Mbps PHY rates and about −32 dBm RSSI. The AP and bridge read MTU 1500.

The root's source-bound iperf3 receiver measurements were:

| Streams | Client → root server | Root server → client |
| --- | ---: | ---: |
| One | 839.815 Mbps | 747.816 Mbps |
| Four | **1,034.582 Mbps** | **1,001.848 Mbps** |

The root captured all 28 test TCP handshakes at both the 5 GHz client and existing 6 GHz backhaul, with an IP TTL decrement across the relay; zero test handshakes crossed Ethernet. Four-stream loaded ping p95 was 9.109/9.489 ms by direction, with zero lost probes or TCP retransmissions in those runs. Relay scoped FORWARD counters advanced in both directions, reaching roughly 1.488 GB client→root and 1.391 GB root→client over the full experiment. These counters include all phase traffic; the receiver values are specific six-second runs. This validates a manually provisioned source-specific path between two radios. It is not evidence that the production controller selects such a route automatically, and the loaded RTT is not per-hop idle latency.

Relay [loaded peer, route and counters](evidence/t2-fronthaul5-twohop-relay-2026-11-30/load.txt), [end counters](evidence/t2-fronthaul5-twohop-relay-2026-11-30/end-load.txt), [AP and rollback receipts](evidence/t2-fronthaul5-twohop-relay-2026-11-30/relay-raw.tar.gz) and [restoration proof](evidence/t2-fronthaul5-twohop-relay-2026-11-30/restore.txt) are preserved. The [root companion report](t2-fronthaul5-routed6-2026-11-30.md) contains packet captures and raw iperf3 JSON. The direct one-hop A/B/A result is reported [separately](t2-real-5ghz-client-capacity-relay-2026-11-30.md).

Afterward the relay restored its original boot and wireless/network digests, exact stock 30 Mbps TDMA tuple, 5580/80 and 2462/20 channels, Ethernet carrier and 6 GHz management reachability. The scoped firewall rules, AP, bridge, scripts and credentials were removed. The root independently restored its temporary source route, endpoint and client station.

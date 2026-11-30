# Paced traffic on the existing 6 GHz backhaul

The unchanged root `.38` to relay `.39` 6595 MHz/160 MHz link ran six source-bound, eight-second transfers with the already tested receive-processing treatment: all four RX queue masks on **both** VAPs read `b` for the entire A1/B/A2 sequence, then returned to `0`. Four independent `iperf3` processes each used two TCP streams. A1 and A2 were unpaced; B paced each stream at 270 Mbit/s, for 2.16 Gbit/s aggregate nominal load. A monotonic, source-bound 10 Hz ICMP probe continuously measured service during each exact common transfer window. The relay's four temporary bound listeners and exact `.1→.2/wmbhsta0` INPUT exception had local self-cleaning timers; radio, route, persistent config and management service were unchanged.

| Phase | Root→relay receiver | Relay→root receiver | Loaded RTT p95 |
| --- | ---: | ---: | ---: |
| A1 unpaced | 2,387.033 Mbps | 2,467.237 Mbps | 20.400 / 20.003 ms |
| B paced | **2,151.918 Mbps** | **2,149.783 Mbps** | **10.506 / 9.991 ms** |
| A2 unpaced | 2,272.896 Mbps | 2,509.100 Mbps | 15.739 / 23.137 ms |

All six probe windows had **81/81 replies**, no scheduler misses, and each transfer cleared 2 Gbit/s. Pacing reduced p95 latency relative to both unpaced brackets, but the root→relay paced p95 was 0.506 ms above the 10 ms target; relay→root passed at 9.991 ms. The paced root→relay run had 92 TCP retransmissions, relay→root had zero. This is a balanced throughput/latency result for one router-to-router link and fixed test load, not proof of 2 Gbit/s on a consumer client or across two hops.

The [relay CPU/softnet/PHY trace and exact guard receipts](evidence/t2-backhaul6-paced-relay-2026-11-30/) cover the full run. Root's companion [report](t2-backhaul6-paced-root-2026-11-30.md) contains the source-bound probe samples and all iperf receiver JSON. After the trial both routers read all eight masks as `0`; relay temporary listeners, rule and stages were removed. Relay boot and association stayed unchanged, and source-bound fallback ping passed after cleanup.

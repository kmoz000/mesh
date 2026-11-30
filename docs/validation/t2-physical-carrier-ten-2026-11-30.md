# Ten physical Ethernet carrier-loss cycles on T2

On 2026-11-30, an isolated client on relay T2 `.39` maintained a DHCP lease `198.18.88.3/29` while the actual SSDK port-1 PHY powering `eth0` was turned off and on ten times. Root T2 `.38` offered the same destination on an isolated tagged Ethernet port and an independently authenticated native four-address WDS path. A local relay watcher restored the PHY and removed a narrowly scoped 6 GHz management SSH rule; the root had independent fixture and firewall timers. The production routes and stock wireless service were untouched.

The relay ran the event-driven uplink hardware harness from `5b3933c`, SHA-256 `a55f7e32b7f251cc2785341344403a5435ea2312aa331435dd48b2611edbc562`. The harness uses the same Linux carrier listener and bridge manager that ship in `cameshd`; the station and AP came from alpha.6.

The relay Manager selected native `csta88` and then `eth0.4091` in **all ten cycles**. Each raw 100 ms carrier log contains a sampled 0 and ends at 1. Root independently matched source-bound client TCP SYN/SYN-ACK traffic on WDS during all ten strict carrier-down windows, no VLAN response in those windows, and wired responses during every restored window. Its independent per-port data and cleanup evidence are in [the root hardware report](t2-physical-carrier-root-2026-11-30.md). The relay's 1500 source-bound connection attempts at 100 ms intervals yielded 1378 successes and 122 failures; the worst last-good to next-good interval was **1.600 s**. This meets the 5 s target for this isolated client and fault schedule. The maximum is an observed sample gap, not a bound on all network conditions.

| Cycle | First sampled carrier 0, relay uptime s | Last sampled carrier 0, relay uptime s | Manager Wi-Fi → wired selections, UTC |
| --- | ---: | ---: | --- |
| 1 | 323225.85 | 323227.83 | 01:05:19.877 → 01:05:25.162 |
| 2 | 323242.48 | 323244.56 | 01:05:36.665 → 01:05:41.902 |
| 3 | 323254.03 | 323256.13 | 01:05:48.138 → 01:05:53.393 |
| 4 | 323265.60 | 323267.57 | 01:05:59.697 → 01:06:05.415 |
| 5 | 323276.00 | 323278.09 | 01:06:10.179 → 01:06:16.406 |
| 6 | 323302.21 | 323304.19 | 01:06:36.249 → 01:06:41.482 |
| 7 | 323313.65 | 323315.75 | 01:06:47.596 → 01:06:53.352 |
| 8 | 323324.16 | 323326.16 | 01:06:58.378 → 01:07:03.081 |
| 9 | 323335.62 | 323337.70 | 01:07:09.727 → 01:07:15.522 |
| 10 | 323347.17 | 323349.26 | 01:07:21.293 → 01:07:26.573 |

A separately bound, paced iperf3 TCP connection to root namespace `198.18.88.4:5202` sent 23,855,104 bytes and the receiver reported 23,277,936 bytes over 190 s, with 116 retransmissions. It stalled briefly **before** cycle 1, so it is evidence that the socket later resumed across the campaign, not proof of uninterrupted payload in each fault window. An additional, separate eleventh physical loss tested a single existing TCP echo socket from `.3:38289` to `.4:5203`: carrier was 0 from relay uptime 323411.72 through 323413.82, and request 529, sent at 323411.469, received its reply at 323412.334 while carrier was 0. The same socket continued through all 1050 numbered exchanges. Root independently captured the same source port and bidirectional 4-byte payload on WDS during the loss and on wired after recovery. This extra test is kept separate from the ten-cycle result.

Raw relay receipts, including all carrier CSVs, Manager log, complete connection CSV, iperf3 JSON, DHCP log, and 1050-echo log, are in [relay-raw.tar.gz](evidence/t2-physical-carrier-ten-2026-11-30/relay-raw.tar.gz). The first manual station creation attempt returned a duplicate-VIF error; only the owned test STA was removed and the exact alpha.6 `cameshd backhaul form` then associated with WPA3-SAE, PMF, Multi-AP and four-address mode. This failed preflight is retained in the narrative rather than treated as a fault-cycle failure.

After collection, the Manager was stopped and both router fixtures were restored. On relay: `eth0` carrier 1 and SSDK port 1 enabled, stock ath1 5580/80, private `csta88`, `eth0.4091`, `cab88`, `caclient88`, and the temporary SSH firewall rule all absent. Relay boot ID remained `ca6c9a17-1b59-4e82-9844-dee69d2c5a70`; wireless config SHA-256 remained `23349427fff3536227ff4e4836fab23770efcd35d0fb786c42a1a4e313e4ae56`. Root independently confirmed private service, address, VLAN, AP, and credential removal and stock paths restored.

## Released ARM64 binary

The [published alpha.7](https://github.com/kmoz000/mesh/releases/tag/v0.2.0-alpha.7) ARM64 archive SHA-256 is `2d53236830963c94d6f0528d4333d4c92690475badf5ef8194809b48c45a2257`. Both T2s verified the extracted binary SHA-256 `d86c92bee8a5f9f4389b592ae3f15b32119cf1e7ff869dd1a3f1d3ba42c97068`, passed the protocol self-test and scored two eligible live RF windows from nine observations. Each T2 received all 17 source-bound probes. The release binary ran from a temporary path alongside the installed service. The ten physical failover cycles above used the shared event-driven manager harness. [Root readback](evidence/t2-alpha7-release/root.txt.gz) · [Relay readback](evidence/t2-alpha7-release/relay.txt.gz)

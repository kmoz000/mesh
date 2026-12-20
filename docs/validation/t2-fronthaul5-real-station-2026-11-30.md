# One-hop 5 GHz client capacity on the T2

A T2 root radio joined a separate T2 relay’s temporary 5 GHz AP at 5745 MHz, 80 MHz wide, with WPA3-SAE and required PMF. The root client lived in its own network namespace. A server on the other chassis lived in a second namespace on a private bridge carrying the AP and the server veth. There was no Ethernet or second wireless hop on the measured path. Both IP endpoints used MTU 1500. Every iperf3 run used default MSS and six seconds of unpaced TCP, one direction at a time. [Station admission](evidence/t2-fronthaul5-real-station-2026-11-30/B/admission) · [Full-sized client ping](evidence/t2-fronthaul5-real-station-2026-11-30/B/full-ping)

| Radio cap at fresh AP and station admission | Single upload / download | Four-stream upload / download |
| --- | ---: | ---: |
| Stock 30 Mbps | 30.094 / 29.985 Mbps | 30.235 / 29.931 Mbps |
| Temporary 5000 Mbps | 923.394 / 821.749 Mbps | **1444.666 / 1262.852 Mbps** |
| Restored 30 Mbps | 30.130 / 30.131 Mbps | 30.382 / 30.195 Mbps |

The relay reported an active 5000 Mbps TDMA group and the same limit on the exact authorized station. Only the rate field changed on the two test radios during the high-cap treatment. A freshly created AP and client associated at each setting. The maximum receiver result was 1,083,997,416 bytes over 6.002759 s. Four-stream download delivered 947,170,104 bytes in 6.000199 s. The remote receiver counts TCP payload. The driver’s PHY rate is a separate observation. The fixed 5000 treatment demonstrates capacity available on this bench and does not establish automatic controller behavior. [Effective radio and peer limits](evidence/t2-fronthaul5-real-station-2026-11-30/B/relay-active) · [All receiver and latency measurements](evidence/t2-fronthaul5-real-station-2026-11-30/receiver-latency.csv)

During the high-cap runs, source-bound ICMP RTT p95 was 4.575 ms on single-stream upload and 4.242 ms on download. Four streams raised p95 to 16.959 ms on upload and 9.277 ms on download. The corresponding maxima were 25.501 and 11.194 ms, with zero lost pings among 46 and 47 attempts. Idle p95 from 15 pings was 4.816 ms. The ping loop waited for a reply or one-second timeout and then waited 100 ms, so sample counts varied with load. [Per-ping observations and iperf JSON](evidence/t2-fronthaul5-real-station-2026-11-30/B/bench)

The root verified the original TDMA tuple, hardware identity, stock channels, management path and absence of the private STA/namespace. [Root restoration](evidence/t2-fronthaul5-real-station-2026-11-30/restored)

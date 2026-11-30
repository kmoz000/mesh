# Existing 6 GHz backhaul: parallel traffic process check

The 5 GHz 160 MHz DFS trial was stopped at read-only preflight: both T2 QSDK `iw phy` reports list radar-detection widths only through 80 MHz, and no 160 MHz DFS offload was exposed. A regulatory frequency listing and `get_DFS_enable=1` did not establish a supported 160 MHz CAC/radar path. No 5 GHz 160 MHz transmission or channel switch was attempted.

Instead, the unchanged production 6595 MHz/160 MHz `wmbh0` AP to `wmbhsta0` station link between root `.38` and relay `.39` carried short, source-bound traffic. Four temporary `iperf3` listeners bound only `10.98.98.2:5202–5205`; one exact temporary INPUT rule admitted TCP from `10.98.98.1` on `wmbhsta0` to those ports. Existing `:5201`, radio, routing, management and persistent firewall configuration were unchanged. The service had a 120-second local cleanup timer.

Root measured the conservative common launch-to-finish receiver goodput in Mbps:

| Treatment | AP→station | Station→AP |
| --- | ---: | ---: |
| One `iperf3` process, eight TCP streams | 1,372.580 | 1,382.526 |
| Four independent processes, two streams each | **1,671.047** | **1,481.170** |

The four-process treatment improved AP→station by about 22% but remained below 2 Gbit/s. Root observed one core spending 94.9–96.7% in softirq during the measured treatments, which is evidence of a host packet-processing constraint in this specific router test. Relay `/proc/stat` showed a peak 99.0% busy one-second interval on cpu2 during the acquisition, but its average over the 65-second trace was 43.1%; this does not establish sustained relay saturation. Under load, `iw link` showed dynamic PHY rates (including 4211.2 Mbit/s receive and 2467.5–6376 Mbit/s transmit), while signal stayed near −42 dBm. These are last-used PHY rates, not TCP throughput.

[Relay raw CPU/PHY trace and restoration](evidence/t2-backhaul6-parallel-relay-2026-11-30/) are retained. After the run the exact scoped INPUT rule, four listeners and private stage were removed. Boot ID remained `ca6c9a17-1b59-4e82-9844-dee69d2c5a70`; the link remained on 6595 MHz/160 MHz, source-bound route to `.1` remained on `wmbhsta0`, and fallback ping passed 1/1 at 2.001 ms. This router-to-router result does not measure a consumer client or an end-to-end mesh path.

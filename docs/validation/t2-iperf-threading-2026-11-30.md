# Single-link T2 throughput with two iperf3 versions

On the live 6595 MHz, 160 MHz backhaul, the highest eight-second TCP receiver average across six runs was **1.696 Gbit/s**, from root to relay with the installed iperf3. The reverse direction peaked at **1.598 Gbit/s** with the newer binary. Each run used eight TCP streams in one direction. Relay source `10.98.98.2` reached root `10.98.98.1` through `wmbhsta0`. Both endpoints ran on the T2 router CPUs. This fixture does not include a downstream Wi-Fi client.

| Sender / receiver implementation | Relay to root (Gbit/s) | Root to relay (Gbit/s) |
| --- | ---: | ---: |
| Installed iperf3 3.10.1 | 1.510 | 1.696 |
| iperf3 3.22.1, one worker per stream | 1.598 | 1.622 |
| iperf3 3.22.1, sender zero-copy enabled | 1.589 | 1.545 |

The live root peer had a 5000 Mbit/s native TDMA quota. The 3.22.1 server was bound to the root radio-side IP and bridge. Its temporary firewall rule matched only that bridge, the relay source, root destination and test port. Both binaries, the listener and the rule were removed. The test made no change to radio configuration. Each cell is one run. The results give no basis for changing the default sender copy mode or promising 2 Gbit/s single-link goodput.

The new ARM64 binary used the upstream 3.22.1 source tarball with SHA-256 `de018b5252e2a7068c89fac8b35a295d83334f2b7814aa9532a2a8107b04a4a9`. [Upstream source and checksum](https://software.es.net/iperf/news.html) · [Six iperf3 JSON records and relay uptime boundaries](evidence/t2-iperf-threading/measurements.tgz)

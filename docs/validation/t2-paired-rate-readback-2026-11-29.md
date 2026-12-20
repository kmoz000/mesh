# T2 radio rate readback under light traffic

At 20:45:35 UTC on 29 November 2026, both T2s reported the wmesh-bh association on 6595 MHz with 160 MHz channel width. Twelve pairs of concurrent, read-only `iw dev IFACE station get PEER` queries spanned 15.819 seconds. Each pair completed inside 414 ms of starting on the host. Both drivers reported current timestamps within 7 ms of each other for every pair. Root RSSI ranged from −44 to −43 dBm and relay RSSI was −42 dBm.

| Traffic direction | Transmitter PHY readback | Receiver PHY readback | Equal in paired reads | TX / peer RX byte increases |
| --- | --- | --- | ---: | ---: |
| Root AP to relay STA | 6376.0 Mbit/s throughout | 730.0 Mbit/s eleven times, 6376.0 once | 1/12 | 218 / 218 |
| Relay STA to root AP | 1987.2 Mbit/s throughout | 1987.2 Mbit/s throughout | 12/12 | 1420 / 1420 |

The packet counters show very little traffic. Each endpoint provides its own station rate readback and the query carries no per-frame identifier or per-rate timestamp. The measured disagreement therefore cannot identify a specific frame or quantify capacity. A dashboard displaying these values should label their source and direction explicitly. The root's separate vendor station query immediately before sampling listed EHT160, 4 RX and 4 TX spatial streams, 4323M TX and 4804M RX. Neither endpoint's iw output supplied MCS. The earlier 320 MHz dashboard snapshot used a different channel-width configuration.

[Paired counter and rate samples](t2-paired-rate-samples-2026-11-29.json)

## Comparison under a paced TCP load

A single iperf3 TCP stream then sent at a target of 100 Mbit/s for 10 s in each direction, in separate runs. The relay bound the client to 10.98.98.2 and connected to the existing root server at 10.98.98.1:5201. Before and after each run the relay route selected wmbhsta0, association selected the root BSSID on 6595 MHz, and the root bridge learned the relay MAC on the wmbh0 port. Both client commands completed. The existing listener was still available after both tests.

| Data flow | TCP receiver Mbit/s | Active sender TX and peer RX PHY samples (Mbit/s) | Matching samples | Sender TX / peer RX byte increases |
| --- | ---: | --- | ---: | ---: |
| Relay to root | 100.009 | 2467.5, 4211.2, 6376.0 | 7/7 | 130774417 / 130775235 |
| Root to relay | 100.033 | 4211.2 | 7/7 | 130748356 / 130774094 |

The opposite direction, carrying TCP acknowledgements, also matched in all seven paired reads of each test. These counters were read on separate devices at slightly different times. In this capture both ends agreed while carrying traffic. The paced runs establish delivery at the offered load. Peak throughput requires a separate capacity measurement. All PHY values are the driver-reported values and this test does not validate the driver's encoding of a PHY rate.

[Loaded paired samples, route records and iperf3 intervals](t2-paired-rate-loaded-2026-11-29.json)

## Unpaced TCP with eight streams

The same endpoints and path carried one 20-second unpaced run in each direction. Each run included twelve paired rate queries and fourteen one-second RTT probes from the relay data IP. Both boot IDs, source routes, BSSID, and root bridge forwarding port matched before and after. The clients exited and the original listener remained.

| Data flow | Receiver goodput | TCP retransmits | Data-direction PHY matches | Relay-origin probes | RTT min / mean / max (ms) |
| --- | ---: | ---: | ---: | ---: | --- |
| Relay to root | 1.435 Gbit/s | 1 | 10/12 | 14/14 | 2.141 / 2.906 / 3.523 |
| Root to relay | 1.797 Gbit/s | 0 | 12/12 | 14/14 | 2.297 / 3.236 / 4.601 |

During the first transfer relay TX and root RX each cycled among three reported rates (2467.5, 4211.2 and 6376.0 Mbit/s). During the second transfer root TX and relay RX both reported 4211.2 Mbit/s for every pair. These two single-link EHT160 router measurements cover one run per direction. The larger observed goodput was 1.797 Gbit/s. Neither device supplied per-frame MCS. At this load the data-direction station byte counters rolled over during each run, so the throughput calculation uses iperf3 receiver bytes and duration.

[Unpaced TCP, RTT and station samples](t2-paired-rate-p8-2026-11-29.json)

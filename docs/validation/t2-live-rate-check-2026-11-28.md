# Live T2 backhaul rate check — 28 November 2026, 22:15 UTC

Read-only radio inspection and two short, source-bound TCP tests were run on
the live root `G1TK7EY000506` (`10.255.255.38`) and relay `G1TK7EY00023A`
(`10.255.255.39`). The active root `wmbh0` AP and relay `wmbhsta0` station both
reported channel 129 at 6595 MHz, **160 MHz** width, 6665 MHz center, and
signals of −43/−42 dBm. The root's `wifi2.htmode` is `EHT160`; the relay's
`wifi2.htmode` is `EHT320`. The relay's setting does not change the active
AP/STA link width. The dashboard's 320 MHz label agrees with the relay setting
but contradicts both active interfaces; it appears to reflect configuration
rather than the negotiated interface.

The idle station snapshots were reciprocal: root TX and relay RX were
6376.0 Mbit/s, while relay TX and root RX were 1987.2 Mbit/s. These are last
PHY rates, not simultaneous throughput measurements. The driver did not expose
per-direction EHT MCS or NSS in `iw station get`.

`iperf3` used the wireless source addresses `10.98.98.2` and `10.98.98.1`, one
TCP stream for four seconds per direction on port 5209. A source and port
limited temporary root input rule allowed the test; it was removed and
verified absent after the run. No wireless configuration was changed.

| Direction | Sender average | Receiver average | Last full second | TCP retransmits |
| --- | ---: | ---: | ---: | ---: |
| Relay → root | 1091 Mbit/s | **1084 Mbit/s** | 1269 Mbit/s | 0 |
| Root → relay | 1051 Mbit/s | **1044 Mbit/s** | 1203 Mbit/s | 0 |

After the relay-to-root run, relay TX PHY reported 6376.0 Mbit/s and root RX
reported 6376.0 Mbit/s. The initial 1987.2 Mbit/s was therefore an idle rate
snapshot rather than a fixed directional cap. This short test establishes
loaded single-link throughput on this pair, not a long-duration throughput or
multi-link failover qualification. 160 MHz is the active width and limits the
rate relative to a true 320 MHz link.

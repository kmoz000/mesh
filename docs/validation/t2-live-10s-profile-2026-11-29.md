# Live T2 short loaded profile — 29 November 2026 UTC

The installed v0.1.0 pair stayed on its 160 MHz 6 GHz `wmesh-bh` association.
No radio, service or UCI setting was changed. A temporary root firewall rule
accepted TCP 5210 only from relay `10.98.98.2` to root `10.98.98.1`. Two
one-shot, source-bound `iperf3` tests used eight TCP streams for 10 seconds;
the rule was removed and verified absent afterward. An unrelated pre-existing
`iperf3 -s -B 0.0.0.0 -D` process was left untouched.

| Traffic | Receiver average | TCP retransmits | Loaded or adjacent relay PHY sample |
| --- | ---: | ---: | --- |
| Relay → root | 1.38 Gbit/s | 0 | Relay TX 1.987 Gbit/s, read immediately after the run |
| Root → relay | 1.56 Gbit/s | 0 | Relay RX 4.211 Gbit/s, sampled during the run |

One BusyBox `top` snapshot during relay→root showed relay CPU 71% idle and
23% soft IRQ across the device. During root→relay, a relay snapshot showed
61% idle, 23% soft IRQ; a root snapshot showed 95% idle. These coarse samples
do not identify a precise bottleneck. The directional PHY samples are not
application goodput and are not directly comparable to each other because
one was taken after traffic. The reported relay TX rate and zero TCP
retransmits are compatible with a link/driver limit in the relay→root
direction, but this remains a hypothesis requiring synchronized rate, airtime,
retry and CPU counters under a longer load.

Both independent management SSH paths and source-bound relay→root ping worked
before the tests. This profile repeats the earlier 1.41/1.61 Gbit/s order of
magnitude; it does not establish a sustainable maximum or a 2×2 client result.
The direct-client 2.0–3.8 Gbit/s target remains unmeasured.

Read-only inspection of the current root's exact generated AP configs showed
`wmbh0` at channel 129 and `wmbh1` at channel 149 both configured with
`wpa_key_mgmt=SAE` and `ieee80211w=2`. The corresponding live hostapd sockets
and private config files were root-owned, with config and socket timestamps in
the same second. A temporary ARM64 test binary built from commit `96ace8d`
read the exact `wmbh0` and `wmbh1` hostapd sockets and passed
`TestLiveOwnedAPPMFReadback` for each AP. It did not replace the running daemon,
and was removed after the check. This validates the read-only parser on the
root T2, not v3 telemetry between the live nodes.

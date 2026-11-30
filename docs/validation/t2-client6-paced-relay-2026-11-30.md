# Paced 6 GHz T2 client-role comparison: relay evidence

This is one protected, temporary ordinary three-address client role on the
existing relay T2 radio and root 6595 MHz / 160 MHz AP. It is not a distinct
physical client or a simultaneous mesh/client service. The old mesh VIF and
daemon were absent throughout the measured role. A fresh `csta6` ifindex
345 had the same firmware and Linux permanent MAC, SAE/H2E completed on the
exact root BSSID, `get_wds=0`, and a private `.96.2/30` source route. Root
independently required old deauthorization followed by fresh AUTHORIZED/MFP
admission and return traffic before load.

Both VAPs used the same reversible RX packet steering mask `b` on all four
queues for every measured phase. The relay's native QSDK TDMA debugfs config
remained enabled with its existing 5000 Mbps limit and 10 ms × 10 slots.
Each phase had four `iperf3` processes with two streams each in both
directions for eight seconds. A1 and A2 were unpaced. B offered 265 Mbps
per stream with `--pacing-timer 1000` (2.12 Gbit/s aggregate offered per
direction); paired sender JSON confirmed 265 ±0.08 Mbps on every stream,
including reverse. Receiver and source-bound 10 Hz RTT results were:

| Phase | Upload receiver | Download receiver | Loaded RTT p95 up/down | Probe replies |
| --- | ---: | ---: | ---: | ---: |
| A1 unpaced | 2.5291 Gbit/s | 2.3756 Gbit/s | 24.150 / 20.991 ms | 81/81 both |
| B paced | 2.1069 Gbit/s | 2.1122 Gbit/s | 7.983 / 8.216 ms | 81/81 both |
| A2 unpaced | 2.3756 Gbit/s | 2.4043 Gbit/s | 17.444 / 17.815 ms | 81/81 both |

The paired raw sender, receiver, RTT and AP evidence is in the
[root campaign receipt](evidence/t2-client6-parked-station-2026-11-30/paced/README.md)
(commit `1c4485b3c51a21dab3744d6ddc0a00167e17ffa3`).

B passed the preregistered practical gate of at least 2.00 Gbit/s receiver
goodput in **both** directions and loaded RTT p95 no more than 10 ms for
this workload. The unpaced reversals had higher goodput and much higher
latency. This demonstrates a controlled offered-load tradeoff on the same
T2 pair, not an automatic general policy for other clients, radios, or
traffic mixes.

The relay's independent read-only [peer snapshots](evidence/t2-client6-paced-relay-2026-11-30/peer-samples.txt)
contain 40 complete `iw station get` rows spanning uptime
355857.15–355935.58. Sample intervals were 2.00–2.04 seconds. Across the
full 78-second capture, station counters changed by RX 3,125,045,667 bytes,
TX 2,879,595,823 bytes, TX retries 145,415, and TX failures 0; signal
was −43 to −41 dBm. These are radio counters over the whole capture,
including setup/phase gaps, and are not per-phase application receiver
goodput or proof of causal queue behavior. The exact read-only sampler is
[peer-sampler.sh](../../tools/t2-client6-private-join/peer-sampler.sh),
SHA-256 `8f3bd6458191c03d5fae0774d145547ce369d8919aba217e369a28e84fdfaa75`.

Relay RPS guard SHA-256 was
`1248f712e4d62bc125767a34bc90180358721bf3add36d479aba47115e1629ce`;
role guard SHA-256 was
`ef5013043c9b125f1a6519cc4ae4536ce4854f616a3decf8d03b624c1c91cc55`.
Both were armed before load. After all six windows, the relay read back all
four temporary RPS queues at `0`, then explicitly restored the original
mesh role. The [final receipt](evidence/t2-client6-paced-relay-2026-11-30/final.txt)
shows both active markers absent, `csta6` absent, original WPA SAE station
on 6595/160, original four queue masks `0`, source-bound ping 2/2 and wired
carrier 1. Both owned temporary stages were removed. Root separately owns
the paired receiver/sender JSON, AP authorization, latency and root-side
cleanup evidence.
Root's final check confirmed its original peer AUTHORIZED with PMF, four
queue masks `0`, reciprocal ping 2/2, and all private `.96` endpoint and
firewall state removed.

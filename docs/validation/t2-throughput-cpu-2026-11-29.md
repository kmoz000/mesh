# T2 EHT160 throughput and datapath diagnostic — 29 November 2026

This is one bounded, read-only traffic diagnostic on the two installed T2s.
It is a router-to-router measurement, not a client-to-wired-server result or
a maximum-throughput claim. No radio width, qdisc, daemon, route, or persistent
configuration changed. The existing root `iperf3` server at port 5201 was
used. Temporary probe binaries and data were removed from both routers after
the [raw bundle](evidence/t2-throughput-cpu-2026-11-29/) was copied and
checksummed; its [manifest](evidence/t2-throughput-cpu-2026-11-29/SHA256SUMS)
can be verified with `shasum -a 256 -c SHA256SUMS` in that directory.

## Exact path and result

Both daemons still had installed SHA-256
`921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647`
and the previously recorded boot IDs. Relay `wmbhsta0` remained associated
to root BSSID `02:03:7f:12:dd:df` at 6595 MHz/EHT160; relay source
`10.98.98.2` routed to `10.98.98.1` through `wmbhsta0`. The reverse root
source route used `br-lan`. Management `.38 ↔ .39` routes used `wantastic0`;
this overlay is not an independent physical management uplink.

The root station readback reported 4×4 EHT160, −43 dBm, and 4323/4804 Mbit/s
TX/RX PHY at idle. One readback during load reported 3843/3891 Mbit/s at
−44 dBm. PHY readback is a last-used radio rate, not TCP capacity. The
20-second, eight-stream relay→root test used `iperf3 -c 10.98.98.1 -B
10.98.98.2 -p 5201 -P 8 -t 20 -J`. Receiver goodput was **1,444,665,688
bit/s** over 20.061 seconds with **zero TCP retransmits**. It matches the
earlier 1.446 Gbit/s separate-direction run; it does not establish why the
radio PHY-to-TCP ratio is about 37% at the during-load readback. A single PHY
sample, TCP result and interface byte delta cannot distinguish Wi-Fi airtime,
firmware offload, transport implementation, bridge path, or interrupt cost.

Four 35-second, 100 ms source- and device-bound ICMP probes each returned
350/350 replies with zero scheduler misses and valid timing. The fixed
20-second `iperf3` UTC window from 06:24:52 to 06:25:12 contained 200/200
replies per path:

| Probe path | Before-load p95 RTT | During-load p95 RTT | During-load p99 RTT |
| --- | ---: | ---: | ---: |
| Root `br-lan` → relay radio | 3.183 ms | 4.005 ms | 4.774 ms |
| Relay `wmbhsta0` → root radio | 2.424 ms | 3.957 ms | 4.763 ms |
| Root `wantastic0` → relay management | 4.210 ms | 58.514 ms | 61.355 ms |
| Relay `wantastic0` → root management | 2.866 ms | 58.739 ms | 60.902 ms |

Thus the **management overlay** had a marked loaded-latency regression while
the direct radio-address RTT stayed near 4 ms p95. This does not establish
whether queueing occurred in the radio, tunnel, host stack, or another overlay
component. It rules out advertising low loaded latency on this management
path from the direct-radio RTT alone.

`/proc/stat` before/during snapshots on root put CPU2 at 46.62% busy
(45.62% softirq) and CPU3 at 34.14% busy (29.43% system) across the first
13 seconds. BusyBox `top` during traffic showed `ksoftirqd/2` at 27% and the
root `iperf3` server at 17%; the four-core summary showed 56% idle. These
snapshots do **not** prove a CPU ceiling or justify a static scheduler/IRQ
change. Root `wmbh0` RX errors stayed at 1932, and relay `wmbhsta0` RX errors
stayed zero; relay RX dropped rose by 22 across a longer 47-second envelope,
whose cause is not isolated. No production optimization was applied.

The [summary script](../../tools/analysis/t2-throughput-cpu-summary.py)
recomputes goodput, pre/load/post probe RTT and CPU/interface deltas from the
retained files. Reproduction command:

```sh
python3 tools/analysis/t2-throughput-cpu-summary.py \
  docs/validation/evidence/t2-throughput-cpu-2026-11-29
```

The next throughput qualification needs an actual 2×2 client and independent
wired server, with rates compared to that client's live band, width, streams,
security and MLO state. Further T2 tuning needs separate controlled tests of
airtime, offload and CPU/IRQ behavior with both radio and overlay latency
gates; this one run does not identify a safe actuator.

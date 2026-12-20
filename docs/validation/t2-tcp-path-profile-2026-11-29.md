# T2 bidirectional TCP path profile, 29 November 2026

This is one bounded, read-only diagnosis of the reverse-direction TCP collapse on the installed `22c49f1` T2 candidate. It does not establish a cause or a throughput improvement.

## Guard and method

The root `10.255.255.38` and relay `10.255.255.39` retained their expected boot IDs (`f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35`, `ca6c9a17-1b59-4e82-9844-dee69d2c5a70`) and `/usr/sbin/wmeshd` SHA-256 (`921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647`). The root's hourly `wantasticd` check reported no newer release at 04:48:35 UTC. At 04:50:51, more than two minutes later, both overlay addresses, source routes, AP authorization, and STA association were intact; source-bound ping returned 3/3 each way. The same checks held at 04:52:00 after the test. An independent monitor also saw stable management and association throughout.

At 04:51:16–36 UTC the relay ran `iperf3 -c 10.98.98.1 -B 10.98.98.2 -p 5201 -P 4 --bidir -t 20 -J` against the existing root TCP server. No radio, service, scheduler, or firewall setting changed. A 30-second 100 ms source-bound ICMP probe and one-second `/proc/stat`, iperf3 process CPU tick, and `/proc/net/tcp` sampler ran at both endpoints from about 04:51:10. Before and after snapshots included interface counters, `tc -s qdisc`, station telemetry, route, process list, association, boot ID, and binary hash. The relay client exited zero with an empty stderr file.

## Observations

| Direction, four TCP streams each | Receiver goodput | One-second interval rates, excluding startup second | TCP retransmits |
| --- | ---: | ---: | ---: |
| Relay to root | 1,347.4 Mbit/s | 1,321–1,436 Mbit/s | 0 |
| Root to relay | 196.2 Mbit/s | 148–267 Mbit/s | 0 |

All four root-to-relay streams were slow, at 32–65 Mbit/s receiver goodput each. The reverse rate was low across the whole run, not just at startup. The paired probes each sent and received 300/300, with valid timing, zero loss, zero scheduler misses, and zero late replies. The 200 probes in the 04:51:16–36 load window had RTT p99 of 6.84 ms root-to-relay and 6.58 ms relay-to-root. These are round-trip ICMP values, not per-hop one-way latency.

`iperf3` JSON reported host/client CPU utilization 11.5% and remote/server 59.5%, each expressed as a percentage of one CPU core; user/system components were 0.7/10.8% and 2.5/57.1%, respectively. The sampled `/proc/$pid/stat` CPU ticks increased consistently with the server doing more work. This sample does not separate server process work from kernel softirq work or establish CPU saturation.

Across 19 one-second load snapshots, the four root send sockets had aggregate `/proc/net/tcp` `tx_queue` of 3.39–8.20 MB (median 6.11 MB) and a per-socket congestion window of 74–531 segments (median 155). The four relay send sockets had 12.41–14.79 MB (median 13.75 MB) and 633–1,140 segments (median 1,095). These are kernel socket values: `tx_queue` includes queued and in-flight bytes and does not isolate unsent bytes or a driver queue. The relay had the larger send backlog while achieving the higher direction rate. The client JSON's root-originated sender fields reported a much smaller `max_snd_cwnd` and `max_snd_wnd` than the root's contemporaneous `/proc/net/tcp` windows, so those returned client-side sender fields cannot be used to diagnose the remote sender window here. `ss -ti` was unavailable on both routers.

Both wireless qdiscs were `noqueue` with zero qdisc counters before and after; these counters do not measure driver scheduling. `/proc/net/dev` root `wmbh0` TX/RX drops stayed zero. Relay `wmbhsta0` RX drops rose from 1,787 to 1,829 across the 69-second pre/post span, while its TX drops stayed zero; that 42-packet increase is not isolated to the load window and is too small to explain this direction ratio by itself. Root `wmbh0` and relay `wmbhsta0` byte deltas confirm both traffic directions traversed the wireless interfaces.

The result is consistent with earlier bidirectional P4 TCP measurements of 1,244/241 Mbit/s and 1,116/427 Mbit/s (relay-to-root/root-to-relay), while the earlier 200/200 and 400/400 Mbit/s UDP runs were much more balanced at their achieved rates. The separate-direction eight-stream candidate tests reached 1,446 Mbit/s relay-to-root and 1,402 Mbit/s root-to-relay. Thus the reverse collapse is associated with simultaneous bidirectional TCP load in these short trials; the data do not identify whether TCP flow control, CPU/softirq contention, radio scheduling, driver behavior, or another interaction is responsible. No maximum rate, 2–3.8 Gbit/s nearby-client rate, roaming performance, or production capacity claim follows from this test.

Raw JSON, `/proc` traces, pre/post snapshots, and the exact sampler script are in [`raw/tcp-profile-20261129`](../../raw/tcp-profile-20261129/). SHA-256 values are in the adjacent [manifest](t2-tcp-path-profile-2026-11-29.sha256).

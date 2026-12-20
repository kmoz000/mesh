# T2 single-link loaded baseline, 29 November 2026 UTC

The installed production v0.1.0 pair remained on the existing 6595 MHz,
160 MHz single-link backhaul. No radio setting or firewall rule was changed.
`iperf3` 3.10.1 ran from relay `10.98.98.2` to the root's existing server
at `10.98.98.1:5201`, using eight TCP streams for 20 seconds per direction.
The source-bound addresses and the previously inventoried down/no-carrier
wired ports identify the tested path as the radio backhaul. Receiver goodput
is the sum of the eight per-stream receiver rates in each JSON report.

| Test | Receiver goodput | TCP retransmits |
| --- | ---: | ---: |
| Relay → root, 20 s | 1,432.05 Mbit/s | 0 |
| Root → relay, 20 s | 1,601.75 Mbit/s | 0 |
| Simultaneous bidirectional, relay → root, 20 s | 1,164.06 Mbit/s | 0 |
| Simultaneous bidirectional, root → relay, 20 s | 279.52 Mbit/s | 0 |
| Simultaneous bidirectional repeat, relay → root, four streams each way, 20 s | 1,137.49 Mbit/s | 0 |
| Simultaneous bidirectional repeat, root → relay, four streams each way, 20 s | 414.40 Mbit/s | 0 |

A separate 50-second relay-to-root 100 ms ICMP probe ran concurrently with
the two sequential TCP tests: **500/500 replies**, zero loss, zero scheduler
misses, `timing_valid=true`, and 1.587 ms maximum send lateness. Whole-run
RTT was 2.662 ms p50, 4.530 ms p95, 6.109 ms p99 and 11.999 ms maximum.
For steady 2–18 s of the relay-to-root TCP interval, RTT p50/p95 was
2.678/4.441 ms; for steady 22–38 s of the reverse interval it was
3.094/5.126 ms. These are the probing direction's RTTs, not one-way delay.

The simultaneous runs were exploratory and had no paired latency probe. Their
reverse direction was much lower than the separate reverse run in both the
eight-stream and four-stream variants. The cause is not isolated; the link
cannot be described by one symmetric bidirectional throughput figure.
These are **router-to-router** results on one 160 MHz link. They do not meet
the proposed 2.0–3.8 Gbit/s nearby-client target, establish 320 MHz or MLO
capacity, measure a Wi-Fi client to a wired server, or qualify roaming and
fault recovery. The tests were short and used the already running server;
they are a loaded baseline, not a release-wide capacity guarantee.

Raw JSON is retained in ignored `build/field-captures/2026-11-29/`:

| Artifact | SHA-256 |
| --- | --- |
| Forward TCP | `75abb39767c42ac61d79131abee4e2f22d101301230692cf2ac44b3e56310050` |
| Reverse TCP | `176bce2c39bdca6505826b632cbb906c31422affcbdf983ba3bbc44ea7bf9848` |
| Simultaneous TCP | `48b02a182f86fe58f8831b111494c0ba4954978c6ae9d987149f3ac12e7d9317` |
| Simultaneous TCP, four streams each way | `f728aa1838c92b9eacb134f809a9927831a601c8f5c8e4059254c964c72dfa48` |
| Concurrent probe | `721d8d55a1ebffb2fc92fd2feb2ba327b431f2f4332b7463429fce031bbfcf76` |

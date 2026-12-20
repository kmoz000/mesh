# Adaptive simultaneous-service search on the T2 pair

The root's candidate `cameshd` proposed a 1.20 Gbit/s offer in each direction during a fresh session on the 160 MHz T2 backhaul. The first transfer reached 10.91 ms p95. The deterministic calibrator reduced the offer, required two passing measurements and then explored higher offers. Its fastest repeated slower-direction goodput in this session was **1.135 Gbit/s simultaneously each way** at a sender offer of 1.13750 Gbit/s each way. Loaded p95 at that setting was 9.82 and 7.70 ms. Both senders had zero TCP retransmissions in the qualifying windows. In the preceding session the same hardware delivered 1.197 Gbit/s in each direction within the same latency budget twice. The measurements show why a permanent rate taken from one session can miss a service target. [Frozen protocol](protocol.md) · [Earlier matched comparison](../t2-balanced-write-size/README.md)

| Run | Offered per direction Gbit/s | Root → relay Gbit/s | Relay → root Gbit/s | Loaded p95 ms | Probes | Root / relay TCP retransmits |
|---|---:|---:|---:|---:|---:|---:|
| [tuned1](tuned1.tgz) | 1.20000 | 1.1943 | 1.1973 | 10.909 | 160/160 | 0 / 0 |
| [tuned2](tuned2.tgz) | 1.07500 | 1.0739 | 1.0739 | 6.737 | 160/160 | 0 / 0 |
| [tuned3](tuned3.tgz) | 1.07500 | 1.0733 | 1.0733 | 6.624 | 160/160 | 0 / 0 |
| [tuned4](tuned4.tgz) | 1.13750 | 1.1355 | 1.1355 | 9.817 | 160/160 | 0 / 0 |
| [tuned5](tuned5.tgz) | 1.13750 | 1.1350 | 1.1349 | 7.703 | 160/160 | 0 / 0 |
| [tuned6](tuned6.tgz) | 1.16875 | 1.1668 | 1.1667 | 10.300 | 160/160 | 0 / 0 |
| [tuned7](tuned7.tgz) | 1.15312 | 1.1085 | 1.1503 | 8.995 | 160/160 | 444 / 0 |

The search stopped with `run_budget_exhausted`. Before each transfer, the ARM64 candidate (ad7a6397, SHA-256 `05d9faffd3810747bfa2e213b5bd567bdac10b1d0e5d669d4b85f7bb3ff6a7ac`) returned the next probe from only this session's completed observations. The host harness applied each proposed offer to temporary iperf3 senders. No persistent pacing limit was installed. The physical capacity ceiling remains unknown. [First proposal](tuned1.decision.json) · [Final observations](final.input.json) · [On-device decision](final.decision.json)

Each slot used four processes with two streams each, half in reverse, 128 KiB application writes and 18-second windows. The matched campaign's receiver and ICMP scorer was replayed against every raw archive. Both local guards restored their queues, both original boots and configuration hashes matched, and management stayed on Ethernet. [Window command](window.sh) · [Receive queues](restore) · [Ethernet witness](management.json.gz) · [Paired station samples](paired-active.jsonl.gz)

# Physical Ethernet carrier recovery on established T2 TCP connections

**Seven of ten prespecified relay port faults were executed. Six original bidirectional connections completed. Trial 7 reset after Ethernet had returned.** Both endpoints received records 1–96 on that connection and reported ECONNRESET while reading record 97. The integrity stop left trials 8–10 unrun. All seven physical fixtures restored, including the failed trial.

| Observed condition | Result |
|---|---:|
| First application payload back on wired in both directions within five seconds of the physical rise | 7/7 attempted |
| All 420 records delivered in order in each direction on the original connection, through peer FIN | 6/7 attempted |
| Wi-Fi payload mirrored on both endpoints in both directions strictly during sampled carrier zero | 2/7 attempted (3 and 7) |
| All independent continuity, timing and strict-overlap criteria met together | 1/7 attempted (3), 1/10 planned |

The relay ran the clean hold-deadline build ba6c2ca995033ceb65e5fc5367fd6d9742002a28, verified SHA-256 f21fc9a711fa4c96bfd1e8e5fed1bf6579354b2181ae500d01be25edbebc9a32. It retained the five-second fallback hold and required three marked wired TCP responses. Each trial used a new private normal-agent instance, an established 100 ms bidirectional application flow, fresh local watchdogs, and a distinct fixed source port. No physical fault was retried. The seven original flows used ports 53118 through 53124.

| Application direction | Records received | Trials with application segments during strict carrier zero | Range of upper bounds to first restored wired payload | Largest pre-FIN or pre-reset gap |
|---|---:|---:|---:|---:|
| Relay → root | 2,616 | 7/7 | 3.923–4.423 s | 1.675 s |
| Root → relay | 2,616 | 2/7 | 3.923–4.466 s | 3.423 s |

In trials 1, 2, 4, 5 and 6, reverse Wi-Fi traffic during the conservative carrier-zero interval was ACK-only. Reverse application payload resumed over Wi-Fi after carrier rose and before the verified wired return. The gap statistic for the reset stream ends at its last delivered record. Recovery timing uses clock anchors, packet fingerprints and both last-zero and first-up observations. Each isolated server sent replies along the path of the tuple’s last ingress.

## Trial 7 packet evidence

The first returning wired application payload bounded physical carrier recovery to at most 3.923 seconds in each direction. The agent logged full verified return at 21:51:59.668115 UTC on the relay. The last successful application record (#96) reached each end at approximately 21:51:59.94. The following events were captured on the root’s service-namespace wired interface. Time differences in this sequence use one capture clock.

| Root gateway UTC | Apparent channel and event |
|---|---|
| 21:52:00.038656 | Root sent record 97 toward the relay, sequence 552468332:552468460, ACK 325061175 |
| 21:52:00.039012 | An RST arrived bearing the relay's address, sequence 325061175, 356 µs after the previous packet |
| 21:52:00.039096 | The relay's 128-byte record 97 arrived on the same tuple, sequence 325061175:325061303, ACK 552468332 |
| 21:52:00.039139 | A reciprocal RST bearing the root's address appeared, sequence 552468332, 43 µs after that packet |

The first RST arrived roughly 0.37 seconds after the daemon’s successful return receipt, with normal payload and ACK traffic in between. The service-port proof succeeded after the reset, and port 1 stayed up. Neither application logged a close, timeout or content error before receiving its reset. The earlier exit of tcpdump on relay wr3v at carrier loss precludes attributing the first reset to a specific kernel, firewall or forwarding component. The reciprocal RST fits a now-closed server socket receiving the client's crossing packet. No product-level cause is established.

## Restoration and replay

The physical PHY guard restored port 1, each pair of route guards matched before and after snapshots, and all private routes and fixtures were cleared. The per-router executable cache and the separate Wi-Fi management exception were removed. The full post-campaign readbacks matched pre-campaign byte for byte, including installed daemon PIDs, Wi-Fi identity, radio/network configuration digests, carrier, both default routes and reciprocal production Wi-Fi probe results.

The ledger preserves all ten slots. The seventh slot has separate partial measurements and its original stream errors. The 14 directional rows in directions.csv include the reset. To replay any executed slot, run the committed tools/t2-carrier-ten/measure.py with its trial directory and the source port from ledger.json; compressed captures are supported. HTTP health receipts and three marked TCP checks qualify the route but cannot establish continuity of an existing application socket.

## Guest-tested observation for a future reset

Two passive observers can stay attached through the relay VLAN's link-down event by capturing on Linux's `any` interface and applying kernel filters for the pinned VLAN ifindex, exact application four-tuple, and input or output direction. In a disposable OpenWrt 24.10.4 guest, the same observer processes captured two inbound kernel-generated reset responses to ordinary connections to a closed port, one before and one after a down/up cycle, and one outbound reset to a reverse connection. The scoped helper is `tools/t2-carrier-ten/watch-stream-direction.sh`. The guest used tcpdump 4.99.5 and libpcap 1.10.5. The physical QSDK build's support for the `ifindex` filter on `any` still needs admission. This adds diagnostic coverage for a future occurrence. The trial-7 evidence does not justify a change to the forwarding daemon.

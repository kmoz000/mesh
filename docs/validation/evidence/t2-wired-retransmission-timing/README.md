# Why RC6 took 6.817 seconds to deliver the next reverse TCP record

In this RC6 capture, the server retransmitted the first missing bytes over the blocked Ethernet path **29.455 ms before** the same connection's first packet arrived through Wi-Fi. Its next transmission of those bytes came 3.440 seconds later through Wi-Fi. That extra retransmission interval accounts for the additional reverse-direction delivery gap relative to the other two captures.

The table starts at the end of the TCP filter installation on the server router. Both gateway captures share its clock. Byte zero is the first data byte after each sender's SYN. Record 30 begins at byte 3712. All three connections used the same private four-tuple within each run, with no address translation or reconnect. Each run used a new TCP session.

| Release | First client payload at Wi-Fi gateway | First server Wi-Fi segment covering byte 3712 | First advancing client ACK at Wi-Fi gateway | Reverse application gap on relay |
|---|---:|---:|---:|---:|
| RC4 | 3.326961 s | 3.331486 s | 3.332973 s | 3.337 s |
| RC5 | 3.331700 s | 3.390963 s | 3.392910 s | 3.406 s |
| RC6 | 3.340726 s | 6.751262 s | 6.757138 s | 6.817 s |

**RC6.** The server sent bytes [3712,4096) down Ethernet at +0.271, +0.701, +1.551 and +3.311 s. The first Wi-Fi ingress at +3.341 s acknowledged exactly byte 3712, indicating the relay was still waiting for record 30. The server acknowledged further client data over Wi-Fi. It sent [3712,4096) over Wi-Fi at +6.751 s, and the client advanced its ACK to 4096 at +6.757 s. A series of increasing intervals between the same retransmitted bytes is consistent with TCP retransmission backoff. These captures do not expose the kernel's retransmission timer directly.

**RC5.** The first Wi-Fi ingress preceded the server's retransmission of those bytes by 59.263 ms, so the retransmission already took the working return path. **RC4.** On first Wi-Fi ingress the client's ACK advanced on the server side. The server sent newer bytes, the client reported the gap with selective ACKs, and the server transmitted the missing bytes [3712,3968) 4.525 ms after initial Wi-Fi ingress. See the TCP flags, byte ranges and ACKs in the packet timelines. These are three individual runs and do not establish a performance change between releases.

**What a faster path switch could change.** In RC6 the relay's last client data retransmission on Ethernet preceded its logged address-and-route move by 103.525 ms on the relay clock. The next client retransmission used Wi-Fi 1666.501 ms after that move. If the usable route had moved in time for the earlier retransmission, the server could have learned the new path before its +3.311 s retry. The corresponding RC5 margin was 292.455 ms. Actual arrival of the existing flow matters because the private server selected its reply path using each connection's last ingress. A successful probe to its separate health port did not update the data connection's mark. Changing health cadence alone cannot guarantee either sender's retransmission schedule.

Reproduce each row with `python3 replay.py ../rc6-wired-stream-2026-11-30/physical --timeline rc6.tsv`, substituting the appropriate release. The timelines cover the last 150 ms before the block through the ACK of the first missing reverse record. The original captures retain every packet through restoration. [RC4 capture](../rc4-wired-stream-2026-11-30/physical/README.md), [RC5 capture](../rc5-wired-stream-2026-11-30/physical/README.md), [RC6 capture](../rc6-wired-stream-2026-11-30/physical/README.md).

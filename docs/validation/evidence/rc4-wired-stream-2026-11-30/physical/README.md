# One established TCP session on two T2 routers, release RC4

The published ARM64 executable identified itself as `v0.2.0-rc.4` on the relay and matched SHA256 `b56d4b3f7843f5d1665c8ee536b504882826ec9be9eb8a5fd699760a39812657`. Its normal agent ran the wired service route worker for a private /32. A single socket survived loss of wired TCP service, a move to the associated Wi-Fi station, and return to Ethernet in one physical trial.

| Receiver observation | Relay to root | Root to relay |
|---|---:|---:|
| Ordered, CRC-checked 128-byte records | 420/420 | 420/420 |
| Largest time between application reads | 3.433 s | 3.337 s |
| Sequence immediately before / after that gap | 28 / 29 | 29 / 30 |
| Sender TCP retransmissions | 5 | 6 |
| Largest receive gap after Ethernet was unblocked | 102.7 ms | 102.6 ms |
| Wi-Fi backend payload packets during the wired block | 89 | 87 |
| Wired backend payload packets after unblock | 257 | 257 |

Each sender wrote one record every 100 ms for 42 seconds. Both ends retained their original socket inode and completed a bidirectional FIN. Captures on both gateway-facing server interfaces show the same end-to-end TCP four-tuple, with one client SYN and one SYN-ACK on the original wired path. Pinning the source port and closing the listener immediately after its first accept prevents a silent reconnect.

The wired gateway dropped both directions of TCP on the health port and the stream port. Ethernet carrier remained up and fresh ARP and ICMP succeeded during the block. The agent verified Wi-Fi within 1.260–2.369 s of fault injection and verified Ethernet within 1.265–2.364 s of removing the block. Those intervals use the relay clock around SSH requests to the root. Application gaps use timestamps from the receiver of each direction. The root bracketed its two fault-rule changes locally in 12.5 ms. The relay-to-root stream first resumed 3.327–3.340 s after fault injection. The reverse direction's conservative bracket is 2.784–3.893 s.

## Routing condition

Two private L3 gateways reached one TCP server through separate veth pairs. Each served the same mobile source address on its own physical path. The Ethernet gateway used a tagged VLAN. The Wi-Fi gateway used a private MACVLAN above the existing AP bridge. Both forwarded only the test traffic. The server namespace remembered the most recent ingress on each TCP connection with a connection mark. A private output rule sent replies to the mobile address through the corresponding gateway. This setup preserves the four-tuple without NAT. It relies on incoming traffic to update the reverse path. Server-only traffic and independently operated upstream routers with different return policies need their own qualification.

The packet captures observe the server side of each gateway. Seven server payload packets reached the wired gateway during the block, where the forwarding drop applied. The post-unblock Wi-Fi packets include the worker's verified return delay. Packet totals include retransmissions. The analysis uses sequence-checked application records to count delivered data.

The existing daemon, station association, management route, Ethernet link, radio configuration and host default routes were present at cleanup. Both guard baseline comparisons passed. Temporary processes, namespaces, rules, addresses, stage files and the test key were removed. The source-bound management ping passed on wired service, Wi-Fi service and returned wired service.

Run `python3 analyze.py` in this directory to regenerate `result.json` from the compressed endpoint logs, packet traces and clock receipts. The two shell guards record the exact disposable routing and restoration. The traffic probe is in `tools/service-stream`. The parent directory contains the independently run guest control.

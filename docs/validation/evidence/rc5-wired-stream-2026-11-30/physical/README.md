# RC5 physical wired failover with an established TCP session

The GitHub ARM64 tag build for `dfc6d680` ran as a temporary `cameshd agent` on the relay. Its on-device SHA256 was `d30e7c0d5cff81b06c56d075f83918b2e62f9c30045336250e222f00dd9379cb`. The workload used one TCP connection from the mobile private source to a single independent TCP server on the other T2. Each endpoint sent a sequence-checked 128-byte record every 100 ms. No component redialed after the initial handshake.

**Both directions delivered all 420 records in order over the original socket.** One SYN and one SYN-ACK appeared on the wired path before the fault. Neither the relay station interface nor the Wi-Fi side of the backend saw a new handshake. Both endpoint socket inodes stayed constant through FIN.

| Physical observation | Relay to root | Root to relay |
|---|---:|---:|
| Maximum application delivery gap while wired TCP was blocked | 3.346 s | 3.406 s |
| Verified sequence immediately before and after the gap | 29 → 30 | 29 → 30 |
| Sender TCP retransmissions | 5 | 5 |
| Maximum application delivery gap after Ethernet unblock | 105.1 ms | 104.6 ms |
| Payload segments on relay Wi-Fi station during confirmed wired block | 87 | 85 |
| Payload segments on relay Ethernet VLAN after unblock | 256 | 255 |

The root's independent Wi-Fi gateway capture recorded 92 and 90 payload segments during its locally timed block. The relay table uses a narrower interval: its SSH clock brackets exclude the timing uncertainty at each edge. These are packet counts, including retransmissions. The application-level count was 53,760 bytes per direction. Both directions showed the same four-tuple on the VLAN and the Wi-Fi station.

The agent verified the Wi-Fi service path 1.403–2.514 s after wired TCP loss and verified the wired path 1.028–2.178 s after restoring it. Fresh ARP and a wired gateway ping succeeded while wired TCP was blocked. The stock management route responded before the fault, on Wi-Fi fallback and after return. Both routers' baseline comparisons passed, temporary stages and observers were removed, and their existing daemons, radio associations and host default routes were preserved.

The topology, traffic, wired fault and restoration follow the [physical RC4 control](../../rc4-wired-stream-2026-11-30/physical/README.md). Compared with that control, the relay also recorded tuple-filtered passive captures on its physical path interfaces. The wired gateway blocked forwarding in both directions for port 54209 (the daemon's health endpoint) and 54210 (the established stream). The server learned its return path from the most recent incoming packet on each connection. That return routing is a property of the fixture and is required for the continuity result. A server that keeps sending on a failed return path without receiving traffic from the new path has different behavior.

Run `python3 ../../rc4-wired-stream-2026-11-30/physical/analyze.py .` from this directory to reproduce `result.json`. Gaps are timestamped by the receiving endpoint in each direction. The root bracketed the wired TCP filter changes locally. The relay clock bracketed the same remote changes, giving wider uncertainty for its agent events.

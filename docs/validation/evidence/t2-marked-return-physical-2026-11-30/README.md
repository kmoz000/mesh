# One established TCP connection through physical Ethernet loss and return

A T2 relay running the opt-in marked-return worker in a temporary normal-agent instance forwarded all 420 application records in order in each direction. Ethernet carried the initial connection, Wi-Fi carried both directions while relay Ethernet carrier was zero, and the original connection returned to Ethernet. One real switch-port power-off was requested. The clean ELF was built at 03e2c05479b1ffc4b387c948544e8346659f6df5. The release and both installed services were unchanged.

| Measurement on the original socket | Relay to root | Root to relay |
|---|---:|---:|
| Ordered 128-byte records received, 100 ms send cadence | 420/420 | 420/420 |
| Longest gap on the receiver's own clock | 770.127 ms | 775.058 ms |
| Wi-Fi payload segments independently seen at both endpoints during strict carrier zero | 17 | 17 |
| Wired payload segments at root gateway after first wired data returned | 318 | 317 |
| First wired payload after first sampled carrier one | 5.069–5.082 s | 5.168–5.181 s |
| First wired payload after the physical rising edge, allowing for sampling | 5.069–5.192 s | 5.168–5.292 s |

One TCP tuple remained open with relay inode 32748067 and server inode 13519020. The end-of-stream TCP retransmit counter was three on each socket. The first and last carrier-zero observations were 1.98 s apart. The calculation trims clock uncertainty and matches TCP sequence, ACK, flags, length and timestamp options across both Wi-Fi captures. The relay wired capture exited when its interface went down. The surviving wired gateway capture on the root, local receiver sequences, relay route readback and post-return health check establish the return. Cross-end timing assumes the pre-fault clock-offset bracket remains representative over the next eight seconds. The application stayed active while the daemon qualified Ethernet.

The relay's policy table 2417 lost its wired probe route at carrier loss and remained empty at failback. The agent pinned the wired path before the fault, obtained three marked TCP responses after recovery and logged primary service verified at 21:22:14.946799 UTC. A separate QSDK namespace admitted the exact source, nexthop, OIF, mark and allocated table and passed the kernel-request crash-cleanup tests. The gateway host and service lived in private network namespaces, with application return traffic following its last ingress path.

The Wi-Fi SSH monitor completed 115/115 samples. Both routers' local guards reported baseline restoration. The physical port returned enabled with carrier one. Original management and both installed daemon PIDs persisted. Each direction of the production Wi-Fi path passed its final two source-bound pings. The private fixtures and temporary management allowance were removed. The pre-existing lower-priority Wi-Fi default remained installed.

Run `python3 summarize.py .` here to reproduce `summary.json`. The `hardware` directory contains the original directional packet text, application event streams, route, control and clock witnesses. The `mgmt` directory contains the independent SSH samples.

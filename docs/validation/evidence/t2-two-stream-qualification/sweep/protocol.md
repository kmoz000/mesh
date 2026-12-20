Run one fresh protected EHT160 association with the proven bidirectional 2SS maps and default MTU. Confirm the enrolled peer, both negotiated NSS fields, source route, bilateral VAP RPS mask b and unchanged native TDMA. Eight TCP streams run for eight seconds per direction, using ordinary sender-side iperf pacing.

| Fraction of reference capacity | Upload per stream, bit/s | Download per stream, bit/s |
|---|---:|---:|
| 80% | 191600000 | 187400000 |
| 90% | 215550000 | 210825000 |
| 95% | 227525000 | 222537500 |

Run upload then download for each fraction in increasing order. In the fourth window per direction repeat the highest offered rate whose first loaded p95 was at most 10 ms. If no rate qualifies, test 65% once, designated exploratory. Score receiver payload over the common eight-stream interval and report every source-bound in-window ICMP attempt, including loss. Check pacing on both iperf endpoints and exact-peer firmware spatial streams in each window. The capacity references are the previous unpaced steer-only 1.916 Gbit/s upload and 1.874 Gbit/s download.

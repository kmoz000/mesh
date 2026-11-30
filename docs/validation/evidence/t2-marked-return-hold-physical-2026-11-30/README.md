# Physical T2 wired return at the hold deadline

An already-open TCP connection carried all 420 sequenced payloads in each direction through a physical relay Ethernet outage and return. The new agent retained the five-second fallback hold and required three independent marked TCP responses. It scheduled its check at the hold deadline. The relay ran clean commit ba6c2ca995033ceb65e5fc5367fd6d9742002a28 in the same isolated normal-agent fixture as the first trial.

| Application direction | In-order delivery | Longest receiver gap | Wi-Fi data segments seen at both ends during carrier zero | First wired data after first up sample | First wired data after bounded physical rise |
|---|---:|---:|---:|---:|---:|
| Relay to root | 420/420 | 1699.4 ms | 14 | 4.282–4.299 s | 4.282–4.409 s |
| Root to relay | 420/420 | 3446.7 ms | 0 | 4.282–4.300 s | 4.282–4.410 s |

The physical-rise upper bound was below five seconds for both directions. The earlier 03e2c054 trial produced bounds of 5.069–5.192 s toward the root and 5.168–5.292 s toward the relay. Each version underwent one physical fault. Link state sampling brackets the edge and the replay accounts for clock uncertainty using both endpoints' paired pre-fault TCP fingerprints. The five-second hold starts at fallback selection, before the Ethernet carrier rises.

The first and last observed carrier zeros were 1.92 s apart. The Wi-Fi captures matched 14 zero-payload records from root to relay during the conservative carrier-zero interval. The first reverse Wi-Fi application payload followed carrier recovery while the agent still held fallback. The earlier trial did capture bidirectional payload during carrier zero. Both endpoints retained their socket inode and four-tuple through FIN. TCP retransmit counters at socket close were 4 on the relay and 6 on the root. The relay VLAN capture ended when Ethernet went down. The root wired gateway captured 317 and 318 resumed data segments. The relay's original table 2417 lacked the wired probe route after return. The relay logged 3 marked wired TCP verifications and verified primary service at 2026-11-30T21:28:56.578374322Z.

The separate Wi-Fi SSH monitor received 115/115 replies. Both local route fixtures restored their before-state. Port 1 returned enabled, the temporary management allowance and private stages were removed, and the original installed daemons, both default routes and bidirectional Wi-Fi service survived. A pre-fault setup refusal and cleanup are preserved in `refusal.txt`.

Run `python3 summarize.py .` to reproduce the measurements from the archived packet, carrier and application witnesses. This was a controlled two-router service with independent reply routing and a fixed application tuple.

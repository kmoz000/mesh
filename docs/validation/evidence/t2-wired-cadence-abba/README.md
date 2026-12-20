# Matched wired failover on two physical T2 routers

Each of the four established TCP sessions delivered all 420 numbered records in both directions over one socket, with one handshake on Ethernet before the fault and no reconnect on Wi-Fi. A used the released RC6 binary. B used the clean integrated build at `696106cf` with the adaptive TCP health deadline on the wired primary.

| Run | Wi-Fi service verified after fault, s | First established-flow Wi-Fi ingress, s | Upload delivery gap, s | Download delivery gap, s | Upload / download retransmissions |
|---|---:|---:|---:|---:|---:|
| A1 | 1.974–1.986 | 3.370 | 3.426 | 6.850 | 5 / 6 |
| B1 | 1.187–1.200 | 1.641 | 1.703 | 3.445 | 4 / 5 |
| B2 | 1.318–1.331 | 1.567 | 1.613 | 1.676 | 4 / 4 |
| A2 | 1.923–1.936 | 3.374 | 3.431 | 6.854 | 5 / 6 |

Both B windows were shorter than either RC6 bracket for all three data-path timings. The [raw results](results.json) preserve the independent agent-clock and packet-calibrated bounds, wire return, retry counts and device-verified executable hashes. The AP and relay kept their original RF and management settings. All four windows passed the baseline comparisons and removed their private stages.

The test changed the agent executable and kept the private service topology, bidirectional traffic generator, source addresses, management path, and TCP-only fault the same. One exploratory run between A1 and B1 used an earlier development build. Its [partial record](exploratory/README.md) is excluded from the four-window comparison.

The first Wi-Fi ingress is the first existing-connection data packet at the server-side Wi-Fi gateway after the wired drop. The agent's independent health connection does not set the data socket's return-path mark. Application gaps use the local clock at each receiver. Differences in time within a single TCP retransmission cycle can affect the reverse gap even when the switch is faster.

To align the agent's relay clock to the private filter on the server, the replay pairs identical TCP packet headers and timestamps in the two saved wired-interface captures. Only unique matches enter the calculation. For a server-to-relay packet, the timestamp difference (server minus relay) is a lower bound on clock offset because delivery takes nonnegative time. A client-to-server packet gives an upper bound. Windows of two seconds before the fault and three seconds after restoration independently bracket the offset. The table uses their outer envelope and assumes no excursion outside it between the two windows. The wider SSH-only bounds in the underlying results make no such interpolation. The agent's verification time is also evaluated against the uncertainty between insertion of the first and last filter rule on the server.

Reproduce the four results with `python3 compare.py`. Each window contains the device SHA256 receipt, management/cleanup checks, raw application records, agent events and both directions' packet traces on each device. The [historical TCP packet reconstruction](../t2-wired-retransmission-timing/README.md) explains how those physical capture points constrain the timing.

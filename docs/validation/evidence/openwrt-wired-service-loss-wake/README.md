# Wired service carrier notification on OpenWrt

The normal agent switched an established bidirectional connection to Wi-Fi on all four trials. In this isolated guest the event-aware build verified forwarding 58–85 ms after the first observed carrier-zero sample. The bracketing polling controls took 147–218 ms. Each connection delivered all 220 records in order in each direction, reached peer FIN and returned to Ethernet. The two independent defaults and management path survived every trial.

| Execution order | Build | First zero → verified carrier and withdrawn /32 | First zero → verified Wi-Fi TCP service |
|---|---|---:|---:|
| A1 | Polling | 162.4 ms | 218.3 ms |
| B1 | Kernel wake and polling | 3.5 ms | 84.7 ms |
| B2 | Kernel wake and polling | 7.0 ms | 58.2 ms |
| A2 | Polling | 111.6 ms | 147.3 ms |

The guest used two spare virtio NICs on a private QEMU hub, a temporary service VLAN, two hwsim radios and a dedicated un-NATted TCP service. A1 and A2 used source c0bcdedae41fb0de9654fe288870f2e475beda4c. B1 and B2 used the development binary with the implementation subsequently committed as 72d67905e8ba3f13803f986d7223f8cb62e768b8. The fixture checked each binary digest before every run. The host waited for warm service, sampled an existing primary-service SYN and dropped only the spare client's emulated carrier via QMP. The guest observed carrier zero, then withdrew its test host route to reproduce the platform path. The post-withdrawal TCP service proof and full-budget return checks were the same in both builds. The number of temporary probe marks and tables at exit was zero.

The timing origin is the sampled first zero on the guest clock. The before-fault and first-zero timestamps give a bound on the actual edge in each log. The SYN capture and control round trip do not place faults at an identical sub-millisecond point in the polling cycle. The results measure verification latency at this operating point, not the probability of preventing a physical reset or a missed payload retransmission. No physical router ran the event-aware build in these trials.

To reproduce, stage the two Linux ARM64 binaries as `a` and `b`, the existing `tools/service-stream` executable as `stream`, the accompanying `guest-flow.sh` and checksums in the guest. The fixture expects spare virtio eth1/eth2 and empty hwsim phy0/phy1; the private QMP netdev device ID is `trialwire`. Use a fresh host directory containing an executable `ssh` wrapper for this guest and the QMP UNIX socket named `qmp`. Run `python3 run.py HOST_DIRECTORY /absolute/private-guest-stage`. Results are logged in execution order. The exact binary checksums and guarded guest script are included. Both complete Linux ARM64 unit-test packages (`internal/uplink`, `internal/routefailover`) passed on the same guest.

A separate subsequent build at 12e5c01c logged the accepted worker wake at 22:38:36.626605 UTC, the existing verified-withdrawal receipt 8.535 ms later and verified Wi-Fi service 45.901 ms after the accepted wake. This fifth guest run independently validated the new receipt and completed 220 records in each direction through wired return. It is excluded from the A/B/B/A comparison. In the original four-slot build neither emitted netlink message type nor accepted hint was recorded, so the timing difference alone cannot identify which wake fired. [Accepted-wake trace](follow-up-accepted-wake.log)

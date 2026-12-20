# Paced TCP on a dedicated 160 MHz T2 client

**The dedicated client delivered 2.107 Gbit/s uplink and 2.112 Gbit/s downlink with loaded ICMP p95 of 7.983 and 8.216 ms.** Both directions passed the predeclared 2.00 Gbit/s receiver-goodput and 10 ms p95 latency criteria. Every scheduled in-window ICMP probe received a reply.

| Traffic | Client → AP receiver Gbit/s | Loaded p95 ms | AP → client receiver Gbit/s | Loaded p95 ms |
| --- | ---: | ---: | ---: | ---: |
| A1, unpaced | 2.5291 | 24.150 | 2.3756 | 20.991 |
| B, 265 Mbit/s per TCP stream | **2.1069** | **7.983** | **2.1122** | **8.216** |
| A2, unpaced | 2.3756 | 17.444 | 2.4043 | 17.815 |

Two T2 devices supplied the AP and the dedicated client. The relay parked its mesh station and daemon, then authenticated the new unbridged three-address station `csta6` (ifindex 345) using WPA3-SAE and protected management frames. It used the T2's permanent radio MAC. The AP observed the original authorization end and the fresh protected association begin. The private client source was 198.18.96.2 on csta6 and the destination was 198.18.96.1 on the root AP bridge. The RF link remained at 6595 MHz, 160 MHz width, and the native scheduler configuration remained at 5000 Mbit/s. All four VAP receive queue masks on each endpoint read `b` (CPUs 0, 1, 3) before and after every measured direction.

Each direction ran separately for eight seconds using four iperf3 3.10.1 processes with two streams each. Receiver payload bytes divided by the common elapsed time across the four processes give the reported goodput. In B the client-to-AP direction delivered 2,120,067,712 bytes over 8.05 s and the AP-to-client direction delivered 2,120,079,824 bytes over 8.03 s. The independent source-bound ICMP probe ran at 10 Hz and received all 81 replies in each of the six windows.

Only B requested sender pacing, with `-b 265M --pacing-timer 1000` for each stream (2.12 Gbit/s aggregate offered). Both endpoint reports recorded 265,000,000 bit/s as the negotiated target on every port, including the four reverse-direction server processes. Averaged over individual sender streams, measured rates ranged from 264.94 to 265.08 Mbit/s. The target and measured rates at both ends are in [sender-pacing.csv](sender-pacing.csv).

This is one observed operating point for this offered load, topology, RF condition and pair of endpoints. The mesh daemon and its original secure association returned after the trial. The original four queue masks on both endpoints returned to zero. The root test listeners, address and firewall rules were removed. The restored root-to-relay service ping succeeded twice at 1.664 and 1.798 ms.

For replay, extract each phase into its own directory and run the following commands in this evidence directory.

```sh
for phase in A1 B A2; do
    mkdir -p "$phase"
    tar xzf "$phase.tar.gz" -C "$phase"
    python3 ../dedicated-role/score.py "$phase"
done
python3 verify-pacing.py .
```

The archives include per-stream sender and receiver JSON from both endpoints, the shared uptime boundaries, ICMP samples and peer statistics. [Queue readbacks](mask-readbacks.csv) cover both ends of all six transfers.

# Measured handshake latency as a parent-selection signal

A three-node OpenWrt hwsim fixture ran two matched trials. The leaf initially associated directly to the root; the alternative was a relay with its own root connection. The existing degraded-link fixture made the direct signal weak enough for candidate exploration. Both paths used the same source-bound HTTP endpoint and 1 MiB upload and download. Both endpoint bridges paced payloads at 16 Mbit/s. A Linux traffic-control classifier added 12 ms only to the service's TCP SYN+ACK leaving the root's old direct wireless port. The relay path bypassed this classifier.

| Run | Baseline upload / download | Candidate upload / download | Leaf decision |
| --- | --- | --- | --- |
| Published RC5 | 14.90 / 14.86 Mbit/s | 15.16 / 15.15 Mbit/s | Rolled back to direct root |
| Latency-aware build | 14.89 / 14.84 Mbit/s | 15.24 / 15.25 Mbit/s | Retained relay |

On the latency-aware build, the agent measured upload/download TCP connect times of 12.412/14.629 ms on the old path and 0.302/0.456 ms on the relay. Independent packet capture at the leaf bridge measured SYN-to-SYN+ACK intervals of 12.192/14.381 and 0.116/0.197 ms respectively. The throughput changes stayed below 3% in either direction. The controller reconciled outcome 2, the relay AP reported the leaf authorized, and all five fresh source-bound pings reached the root. The continuous ping received 131/138 replies with a 447.6 ms maximum gap during the trial. This is a controlled connection-setup experiment; it measures one successful trial per build, with deliberately injected TCP handshake delay.

In the disposable guest, stage the appropriate ARM64 executable at `/tmp/ca-handshake-binary`. With current `tools/vlab/lab.sh` and `parent-switch.sh` installed in `/root`, run `sh /root/lab.sh parent-handshake-negative` for published RC5 or `sh /root/lab.sh parent-handshake-gain` for the latency-aware build. Finish with `sh /root/lab.sh down`. Binary SHA256 digests were `d30e7c0d5cff81b06c56d075f83918b2e62f9c30045336250e222f00dd9379cb` and `592143f869ea2e8de4d613df5aa31a424307c49cbe84791dc0b884758008834b`, respectively. [RC5 control](rc5.txt) · [Latency-aware decision](latency-gain.txt) · [Leaf packet timestamps](packets.txt)

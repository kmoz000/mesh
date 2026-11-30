# Time between service probes under Wi-Fi 7 link loss

On 30 November 2026, a normal ARM64 agent moved its service to a separate SAE station after one OWE AP member was disabled, then returned automatically when the member was enabled. The two-minute comparison used the same isolated OpenWrt 24.10.4 VM. Each arm created both AP members, both stations and the private management path afresh. The [existing fixture](../../../../tools/vlab/mlo-service-host-integrated.sh) ran with 30 seconds of ping recording at a 50 ms interval.

| Run | Build | Replies | Longest reply gap | Fault to verified standby TCP |
| --- | --- | ---: | ---: | ---: |
| 1 | [Published RC3](rc3-first.tgz) | 556/600 | 2.244 s | 2.31 s |
| 2 | [Revised timing](change-first.tgz) | 566/600 | 1.741 s | 1.79 s |
| 3 | [Revised timing](change-second.tgz) | 567/600 | 1.703 s | 1.74 s |
| 4 | [Published RC3](rc3-second.tgz) | 555/600 | 2.297 s | 2.26 s |

Each run had one consecutive burst of lost packets. All four returned the service to the primary and delivered all three source-bound management probes. The new worker counts the time a TCP check spends waiting for a reply toward the next probe interval. It still requires the same failed probes, live standby check, final primary check, exclusive address ownership, and verification of forwarding after the move.

The published RC3 executable SHA-256 was `3aa7d136312835bb674fd152bd1557e89069c15bcbff365cc0b5297d09d1b7e5`. The `dc94af7b` executable SHA-256 was `6fbf22cc38cc01b232766c0df36c37191077b3a4ac7ec0f6996bb47176ad4320`. Each archive includes the packet timestamps, independent traffic marks, agent log, final route and management pings. Longest gap is the maximum difference between consecutive received packet uptime timestamps. Fault-to-standby is the difference between the AP DISABLE and independently verified fallback TCP marks. The experiment measures simulated service recovery on provisioned radio paths. Physical T2 link-loss latency requires an over-the-air measurement.

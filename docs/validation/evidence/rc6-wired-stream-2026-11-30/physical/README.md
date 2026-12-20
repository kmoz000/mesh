# RC6 physical wired failover with an established TCP socket

The relay ran the GitHub ARM64 build as a temporary normal agent. The hardware readback and local ELF both had SHA256 `fa4cd262911fa8efd1bebc0f0d921eb02a7ceec52e24c28da1d19f5dffbf53b4`. The production installations continued to run.

**The original socket delivered all 420 sequenced 128-byte records in each direction.** Both directions moved from the private Ethernet VLAN to the existing Wi-Fi connection and returned to Ethernet. The client and server kept their socket inodes through FIN. Both sides captured one original handshake on Ethernet and zero handshakes on Wi-Fi.

| Receiver observation | Relay to root | Root to relay |
|---|---:|---:|
| Largest delivery gap during the wired TCP block | 3.402 s | 6.817 s |
| Record numbers across that gap | 29 → 30 | 29 → 30 |
| Largest delivery gap after wired TCP returned | 107.6 ms | 106.2 ms |
| TCP sender retransmissions | 5 | 6 |

The agent verified Wi-Fi 1.205–2.315 s after the wired block and verified Ethernet 1.285–2.374 s after it cleared. The agent bounds include clock-bracketing uncertainty. Each application gap uses only its receiver’s clock.

The private gateway dropped TCP on the service and existing stream ports while ARP and wired gateway reachability continued. The fixture routed each connection’s replies according to the last ingress path, preserving the four-tuple without translation. The result applies to that return-path behavior. Stock management remained reachable, both routers matched their saved baselines, and all private stages were removed. The [RC5 capture](../../rc5-wired-stream-2026-11-30/physical/README.md) used the same fixture.

## Station inactivity sample

All 8 read-only samples were on the same station instance and peer. The kernel-reported inactivity field was present in 8/8 rows. Seven rows reported 0 ms and one reported 1000 ms. The sampler ran before the failover test. The [sample rows](station-samples.jsonl.gz) and [driver readbacks](station-iw.txt) characterize telemetry availability on this peer.

Run `python3 ../../rc4-wired-stream-2026-11-30/physical/analyze.py .` from this directory to reproduce [the sequence, timing and packet counts](result.json). The [device receipts](receipts.txt) include the executable identity, return routing and cleanup.

# RC7 release confirmation on physical wired and Wi-Fi service paths

The GitHub ARM64 package for `v0.2.0-rc.7` ran as a temporary normal agent on the relay. Its reported version and SHA256 `2ee48820c9ad19ffa5c8ab478adb41c6fd4ea4319239f630b82dcd2fe5809a35` matched the clean [tag build](build.txt). Both endpoints kept their original installed services and Wi-Fi association.

The original full-duplex socket delivered all 420 numbered 128-byte records per direction across wired TCP loss and return. The four-tuple and socket inodes stayed fixed. The wired captures saw the single opening handshake; the Wi-Fi captures saw no new SYN.

| Measurement | RC7 |
|---|---:|
| Wired fault to verified Wi-Fi service | 1.288–1.300 s |
| End of wired filter insertion to first existing-flow Wi-Fi ingress at server | 1.612 s |
| Relay-to-root maximum delivery gap during fault | 1.688 s |
| Root-to-relay maximum delivery gap during fault | 3.424 s |
| Upload / download TCP retransmissions | 4 / 5 |
| Ethernet unblock to verified wired service | 0.994–1.006 s |

The release check used the [matched physical comparison](../../t2-wired-cadence-abba/README.md) fixture. The wired fault affected TCP while ARP, carrier, management, and the alternate Wi-Fi path remained available. The private server selected each socket's reply path from that connection's most recent ingress. Both routers passed their original baseline checks and removed the private stages. Receiver gaps use a single local clock. Agent bounds use the surrounding packet pairs; broader SSH-only bounds are included in [timing.json](timing.json).

Replay the socket identities, application sequences and interface captures with `python3 ../../rc4-wired-stream-2026-11-30/physical/analyze.py .`. Run `python3 ../../t2-wired-cadence-abba/compare.py ../rc7-wired-stream-2026-11-30/physical` to replay the packet-clock calibration. The [hardware receipts](receipts.txt) include on-device executable identity and cleanup.

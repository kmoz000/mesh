# Real 5 GHz client capacity under admission-time TDMA limits

Two T2 routers formed a private 5745 MHz/80 MHz WPA3-SAE, PMF-required AP–station link. The root's distinct managed station had MAC `0e:03:7f:12:41:41` and a client IP `198.18.88.5/29` inside its own namespace. The relay hosted the private AP on an owned VIF and a separate `198.18.88.4/29:5202` server namespace behind only the isolated `cab88` bridge. Both native links and endpoints read MTU 1500. The stock 6 GHz management backhaul remained available; no Ethernet or private WDS uplink was in this data path. This measures **one real 5 GHz client hop**, not end-to-end mesh forwarding.

Both `wifi1` TDMA radios started at QSDK tuple `1 0 30 64 0 1000`. A1 used a fresh AP and station at that cap. For B, both routers applied a local 100-second rollback guard that changed only the radio rate field to 5000 Mbps **before** a fresh AP and station association. For A2, both restored the exact 30 Mbps tuple, destroyed the B pair, and formed a new pair. Relay debugfs showed the effective group **and actual peer** at 30, 5000 and 30 Mbps respectively. The B value is a documented QSDK trial envelope, not a measured capability or a proposed production setting. A live cfg change alone does not alter an already admitted peer's quota on these T2 images.

Each phase ran unpaced six-second TCP iperf3 in both directions at one and four parallel streams, source bound to the client. Receiver goodput, in Mbps:

| Phase | Effective peer cap | P1 client→server | P1 server→client | P4 client→server | P4 server→client |
| --- | ---: | ---: | ---: | ---: | ---: |
| A1 | 30 | 30.094 | 29.985 | 30.235 | 29.931 |
| B | 5000 | 923.394 | 821.749 | **1,444.666** | **1,262.852** |
| A2 | 30 | 30.130 | 30.131 | 30.382 | 30.195 |

The relay's QSDK station table showed 2,402 Mbps PHY rates in both directions at the A1 readback and roughly −32 dBm RSSI. All three peer readbacks include `[AUTHORIZED][MFP]`. The root also ran full-size 1,472-byte ICMP probes. The 1.44 Gb/s peak is below the proposed 2–3 Gb/s same-room target and reflects an 80 MHz client link with its own measured PHY rate. It does not establish a two-hop or consumer-client performance claim.

Relay [A1 peer](evidence/t2-fronthaul5-aba-relay-2026-11-30/A1-peer.txt), [B peer](evidence/t2-fronthaul5-aba-relay-2026-11-30/B-peer.txt), [A2 peer](evidence/t2-fronthaul5-aba-relay-2026-11-30/A2-peer.txt), [AP and rollback logs](evidence/t2-fronthaul5-aba-relay-2026-11-30/relay-raw.tar.gz) and [restoration proof](evidence/t2-fronthaul5-aba-relay-2026-11-30/restore.txt) are preserved. The paired [root report and archive](t2-fronthaul5-real-station-2026-11-30.md) hold all 12 raw iperf3 JSON files and latency samples. Relay cleanup restored the original boot and wireless/network digests, stock 5580/80 and 2462/20 channels, exact TDMA tuple, Ethernet carrier and 6 GHz backhaul; the test AP, bridge, namespace, server, scripts and credentials were removed. The root independently verified its restoration.

# Native WDS client throughput on two QSDK T2s

An independent client behind the relay delivered **1.269 Gbit/s to the root and 1.337 Gbit/s from the root** over a native four-address Wi-Fi link. Both T2s used the integrated ARM64 `cameshd` build from commit `3a12a0f` and the production root AP supervisor. The client was a network namespace with its own MAC and IP. The root bridge contained only the owned AP and the per-station AP/VLAN interface. There was no trial Ethernet VLAN or tunnel in any measurement. This is a six-second same-channel hardware measurement on 5 GHz at 80 MHz, with a 4×4 T2 acting as the station.

## Receiver goodput

Each direction used four parallel TCP streams and a six-second nominal interval, source-bound to the client at 198.18.88.3. The server endpoint was 198.18.88.1. Rates below come from iperf3 receiver reports. Retransmissions are sender counts.

| Phase | Radio setting, both endpoints | Client → root receiver bytes | Mbit/s | Retransmissions | Root → client receiver bytes | Mbit/s | Retransmissions |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| A1, stock association | 30 | 22,849,440 | 29.340 | 22 | 22,555,496 | 30.074 | 0 |
| B, live settings write | 5,000 | 23,376,512 | 30.038 | 1 | 22,598,936 | 30.131 | 0 |
| A2, restore current association | 30 | 23,120,216 | 30.037 | 3 | 22,625,000 | 30.166 | 0 |
| B2, settings before new AP and station | 5,000 | 951,957,192 | 1,268.8 | 186 | 1,002,721,176 | 1,336.9 | 684 |

The station and the client behind it had distinct MAC addresses. The root learned both on `ath4.sta1`. Its WDS port counters increased by approximately 1.016 GB RX and 1.074 GB TX during B2, with no netdevice drops reported. The counters include protocol overhead and acknowledgments. Sampling used port counters, CPU counters and driver station statistics once per second. [Initial route and FDB receipts](evidence/t2-native-wds-capacity-root-2026-11-29/baseline-a1-start.txt) · [First admission, port-counter timeline](evidence/t2-native-wds-capacity-root-2026-11-29/first-port-timeline.txt.gz) · [Fresh admission, port-counter timeline](evidence/t2-native-wds-capacity-root-2026-11-29/fresh-port-timeline.txt.gz)

## Configured versus effective limit

The stock TDMA tuple was `1 0 30 64 0 1000`. Each temporary write changed only its rate field to 5000. The T2 setter printed an error on the write. Independent reads of the radio configuration at both endpoints showed `1 0 5000 64 0 1000`. Router-local watchdogs were armed before the changes.

In phase B, the root's radio reported the new setting while its existing group 0 and the authenticated WDS peer both still reported 30 Mbit/s. The peer quota was 251,658 bytes in the captured interval. [Radio configuration](evidence/t2-native-wds-capacity-root-2026-11-29/live-raise-cfg.txt) · [Full effective group and peer statistics](evidence/t2-native-wds-capacity-root-2026-11-29/live-raise-stats.txt)

For B2, both routers applied the higher setting before the new root BSS and relay station association. The original BSS had been removed. The root read back zero active groups before creating the new BSS and again after enabling the AP but before station association. After the relay authenticated, group 0 and the peer both reported 5000 Mbit/s. The loaded peer quota reached 41,943,040 bytes. The experiment changed the timing of both BSS creation and station admission together. Their individual contributions have not been separated. [Timed AP creation and empty group readback](evidence/t2-native-wds-capacity-root-2026-11-29/pre-admission-raise.txt) · [Fresh radio configuration](evidence/t2-native-wds-capacity-root-2026-11-29/fresh-raise-cfg.txt) · [Effective peer statistics](evidence/t2-native-wds-capacity-root-2026-11-29/fresh-raise-stats.txt) · [Post-transfer driver counters](evidence/t2-native-wds-capacity-root-2026-11-29/fresh-load-stats.txt)

## Restoration and limits

After B2, the live radio configuration returned to 30 while the existing group and peer still reported 5000. The group disappeared when the fixture was removed. A fresh AP started under the original 30 Mbit/s setting. A relay fixture watchdog removed its bridge during the final station attempt, so a new peer entry at 30 was not verified in that last phase. The A1 and A2 low-rate transfers were independently measured. [Restored configuration and live-peer excerpt](evidence/t2-native-wds-capacity-root-2026-11-29/restore-with-peer-stats.txt) · [Final AP startup](evidence/t2-native-wds-capacity-root-2026-11-29/final-stock-ap.txt) · [Empty final group](evidence/t2-native-wds-capacity-root-2026-11-29/restored-empty-stats.txt)

The root boot ID, daemon PID, stock radio, configuration hashes and management routes matched the original state. A source-bound 6 GHz management probe succeeded. The updated supervisor removed its private numeric AP control directory, including the temporary hostapd configuration, at shutdown. All owned test stages were removed. [Before](evidence/t2-native-wds-capacity-root-2026-11-29/before.txt) · [After](evidence/t2-native-wds-capacity-root-2026-11-29/after.txt)

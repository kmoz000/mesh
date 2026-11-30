# Automatic parent selection after an AP telemetry interruption

A three-node OpenWrt 24.10.4 radio simulation ran the agent and controller from commit `2cde470`. The leaf initially reached a root-hosted service directly over Wi-Fi. As the direct link degraded, it measured the alternate route through the relay and switched. The fixture then weakened the relay path. The same running leaf measured the direct path, returned to the root and delivered five consecutive source-bound pings there.

| Automatic move | Continuous probes returned | Longest gap between replies |
| --- | ---: | ---: |
| Direct root to relay | 520 / 527 | 445.2 ms |
| Relay back to direct root | 212 / 218 | 413.2 ms |

After the relay AP authorized the first join, the fixture hid its hostapd control socket for 18 seconds. Traffic kept using the wireless path. The controller requested a fresh independent relay observation 20.358 seconds after receiving the leaf’s terminal outcome. It accepted the new observation and subsequently issued the second parent decision. The leaf journal records one join and one commit for each decision in a single process epoch. [Traffic and controller log](evidence/openwrt-parent-readback-2026-11-30/roundtrip.log) · [Two-switch action journal](evidence/openwrt-parent-readback-2026-11-30/roundtrip.json)

In a comparison run, the published alpha.9 completed the first pair of service measurements and queued the switch. Its controller did not reconcile within the fixture’s 90-second wait after the AP control socket returned. The development build preserves the original outcome time across acknowledgments and can start a new readback when recent reports from the same child and the bound parent station agree. It checks an independently challenged AP observation before releasing the pending command. [Alpha.9 log](evidence/openwrt-parent-readback-2026-11-30/alpha9.log)

The Linux ARM64 development executable had SHA-256 `df6726313736eeb7a297b85ebd68529c20dfb4e9d937b25311422f1695d930a8`. The comparison used published ARM64 SHA-256 `5ab0b4ec260b615389e1a0147e588520a0a3cafc3a013381cbd177afa20c8c1d`. The experiment used hwsim radios, WPA3-SAE, a root-hosted TCP service and a 50 ms requested ICMP interval. It establishes behavior for the simulated topology. An alternate-parent switch among physical nodes remains unqualified.

Reproduce on the project’s OpenWrt guest with `python3 tools/vlab/vlab.py parent-proof-recovery --json result.json`.

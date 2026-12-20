# Isolated 2.4 GHz client trial on the T2 pair

On 29 November 2026 the root and relay each had a 2.4 GHz service AP on its own phy0. Both radios supported hostapd channel switching, one simultaneous operating channel and 20 MHz operation on channels 2 and 11. The root AP used channel 2. The relay AP used channel 11. Neither stock AP reported a client. The active 6595 MHz mesh backhaul ran separately on the relay's phy3.

## Relay channel switch

The relay accepted authenticated management over Ethernet from 192.168.24.250 to 192.168.24.252. A router-local guard recorded the relay boot ID, interface index 22, PHY, bridge, BSSID and wireless configuration SHA-256, then launched its separate deadline process. It required a working source-bound mesh probe and empty station tables. The first live trial switched the relay stock AP from 2462 to 2417 MHz and back to 2462 MHz, with hostapd and iw readback at each step. Both operating widths were 20 MHz. The restored AP was enabled with BSSID 00:03:7f:12:83:83 on br-service. The relay retained its wireless configuration digest 23349427fff3536227ff4e4836fab23770efcd35d0fb786c42a1a4e313e4ae56.

An isolated Linux fixture separately verified rollback after SIGKILL of the channel-switch controller. It also checked refusal before switching when the stock AP had a client or its station enumeration failed. This crash test used the fixture, while the physical rehearsal used normal restoration.

## Paired station association

The root created an isolated unbridged WPA3-SAE/PMF test BSS at 2417 MHz with source 198.18.88.1/30 on its disposable AP VIF. On the first paired run, the relay supplicant discovered that exact BSSID 06:03:7f:12:15:15 at −19 dBm and identified SAE-H2E and CCMP. Its last state after 25 seconds was ASSOCIATING. Linux reported the requested station address 02:b8:de:a8:56:ac. Both the root hostapd disassociation event and relay firmware VAP teardown showed 06:03:7f:12:83:83. This discrepancy motivated a repeat with the observed radio address after verifying that neither router already assigned it to a netdev. The first run issued no throughput measurement.

The repeat used the same firmware-observed address 06:03:7f:12:83:83 for the relay station's Linux netdev and supplicant. The station completed SAE authentication to the expected test BSSID at 2417 MHz. It reported the expected SSID, address and key management suite, and the selected network returned a required PMF setting of 2. The test station ifindex was 149. Each transfer had one TCP stream, a four-second configured duration and a verified source-specific route over the disposable station VIF.

| Direction | Receiver bytes | Receiver Mbit/s |
| --- | ---: | ---: |
| Relay station to root AP | 15,384,304 | 30.139 |
| Root AP to relay station | 14,940,464 | 29.880 |

These are short 2.4 GHz, 20 MHz association and TCP data-path measurements with two T2 routers. The trial did not exercise a roaming handoff, a consumer client or a maximum-rate configuration.

The root hostapd recorded the same station address, association, AP-STA-CONNECTED, completion of the pairwise key handshake and subsequent departure. After teardown, the relay stock AP was again enabled on channel 11 at 20 MHz with its original ifindex, BSSID, configuration digest and zero clients. The test station and test route were gone. The relay mesh probe received all three packets. The router-local guard, its markers, trial binary and credentials were removed.

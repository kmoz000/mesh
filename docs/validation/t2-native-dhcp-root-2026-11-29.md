# DHCP lease across native Wi-Fi failover on two QSDK T2s

An independent client behind the relay acquired 198.18.88.3/29 over tagged Ethernet, renewed it over the native four-address Wi-Fi backhaul, and renewed it again after the wired path returned. The same client MAC `02:ca:fe:88:00:03` and server identifier `198.18.88.4` appear throughout. Each DHCP ACK carried a 120-second lease. The client started without a static IPv4 address and kept the assigned address across both transitions.

The root ran dnsmasq in a separate network namespace with one veth attached to its test bridge. It allowed only the single client reservation. The existing router DHCP listener continued running in the original namespace, and the test required no firewall changes.

| Selected path | DHCP observed on the root port | TCP SYN/SYN-ACK pairs to 198.18.88.1:5201 |
| --- | --- | ---: |
| Ethernet VLAN 4091, initial | Discover, Offer, Request, ACK | 20 |
| Wi-Fi `ath4.sta1` | Two Request/ACK exchanges | 20 |
| Ethernet VLAN 4091, restored | Request, ACK | 20 |

The root capture on the Ethernet port contains 40 client SYNs and 40 matching server SYN/ACKs across the two wired phases. The WDS capture contains 20 of each. One Wi-Fi renewal occurred automatically around the original lease's T1, followed by an explicit renewal. The 5 GHz service used SAE and required PMF. [Wired capture](evidence/t2-native-dhcp-root-2026-11-29/wired-dhcp-tcp.txt.gz) · [WDS capture](evidence/t2-native-dhcp-root-2026-11-29/wds-dhcp-tcp.txt.gz) · [Server transaction and lease file](evidence/t2-native-dhcp-root-2026-11-29/server-leases.txt)

The first relay-side administrative shutdown of its private Ethernet VLAN exposed a QSDK error reading carrier on a down interface. The running Manager did not switch on this event. For the recorded DHCP run the relay restored that interface administratively, then the root detached its own VLAN from the private bridge. This produced the wired reachability failure that triggered native Wi-Fi selection. The root reattached the VLAN for the final DHCP renewal.

## Production AP supervisor on the router

A separate run used the integrated ARM64 `cameshd` executable and the actual root AP supervisor. Its automatic interface allocator created `ath4` on phy2. The supervisor published `qsdk-ready` matching ifindex 132 and root read back MAP 1, backhaul BSS role 64, and WDS 1. Hostapd enabled the secured BSS on 5745 MHz with an 80 MHz channel. The supervisor used a fresh 64-hex-character private SAE file, which its production renderer requires. With `WMESH_ROOT_AP_MANAGE_ADDRESS=0`, the isolated bridge had only its own 198.18.88.1/29 address and the original 6 GHz management path remained on its original bridge. This run launched the actual supervisor and binary from tmpfs without replacing the installed procd service. [Readiness and security receipts](evidence/t2-native-dhcp-root-2026-11-29/integrated-qsdk-ready.txt) · [Executed artifact hashes](evidence/t2-native-dhcp-root-2026-11-29/integrated-sha256.txt)

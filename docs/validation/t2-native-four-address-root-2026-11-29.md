# Native four-address client forwarding on two QSDK T2s

On 29 November 2026 a client behind the relay exchanged TCP in both directions with an isolated root endpoint over a native 5 GHz Wi-Fi link. The client and the relay had different MAC addresses. The root bridge learned both on the same kernel WDS port. The root used a temporary AP on the same channel as its stock AP and the existing 6 GHz backhaul remained available. The client endpoint was a Linux network namespace connected by veth to the relay bridge. The two routers supplied the actual Ethernet and Wi-Fi hardware.

## Client measurements

The root bridge at 198.18.88.1/29 had two ports, the socket-owned AP and its per-station AP/VLAN. No tunnel, VLAN uplink, NAT or Ethernet port connected the test bridges. The independent client at 198.18.88.3 resolved the root bridge MAC. In the reverse direction the root received four replies to four ARP probes and five replies to five ICMP probes. The per-station capture includes TCP SYN and SYN/ACK with the independent client MAC. It records Ethernet headers after Wi-Fi decapsulation. [Driver and FDB](evidence/t2-native4-root-2026-11-29/native-driver.txt) · [Root probes](evidence/t2-native4-root-2026-11-29/native-probes.txt) · [Per-station packet capture](evidence/t2-native4-root-2026-11-29/native-port.txt)

| Direction | Streams | Nominal interval | Receiver bytes | Receiver Mbit/s |
| --- | ---: | ---: | ---: | ---: |
| Client → root | 1 | 2 s | 7,626,616 | 30.317 |
| Root → client | 1 | 3 s | 11,404,448 | 30.411 |
| Client → root | 4 | 10 s | 37,992,624 | 29.764 |
| Root → client | 4 | 10 s | 37,411,976 | 29.929 |

The TCP receiver results came from the relay's source-bound iperf3 runs. The four-stream runs reported 97 sender retransmissions upstream and zero downstream. The stock root TDMA limit was 30 Mbit/s. These tests qualify client forwarding with that limit. The separate throughput campaign measured a higher TDMA limit using a station endpoint. [TDMA A/B/A campaign](t2-isolated-5ghz-tdma-throughput-2026-11-29.md)

## Driver requirement isolated on hardware

A 5745 MHz, 80 MHz WPA3-SAE H2E BSS with required PMF accepted the relay station. Hostapd reported AUTHORIZED, MFP and WDS. With the first AP named `capndhb1`, the driver refused to create `capndhb1.sta1` with EINVAL and logged `Invalid AP VLAN number capndhb1.sta1:-1`. Its installed umac.ko contained the format `ath%d.sta%d` adjacent to that diagnostic. The negative path learned only the station MAC. A scoped QSDK HMWDS table entry mapping the client MAC to the authenticated station appeared in the driver table with flags 0x22, but application traffic still failed. Both root packet captures saw 20 root-sourced ARP requests and zero client-sourced requests. The HMWDS guard removed the temporary entry and independently read back zero entries. [Driver denial](evidence/t2-native4-root-2026-11-29/denied.txt) · [Baseline probes](evidence/t2-native4-root-2026-11-29/control-arp.txt) · [HMWDS probes](evidence/t2-native4-root-2026-11-29/hmwds-arp.txt)

A fresh owned AP named `ath4` on the same radio, with the same BSSID, SSID and key, reported `WDS-STA-INTERFACE-ADDED` for `ath4.sta1`. The kernel assigned ifindex 113, wiphy 2, interface type AP/VLAN. The bridge learned relay MAC `06:03:7f:12:46:46` and separate client MAC `02:ca:fe:88:00:03` on this port. The successful fixture used no manual HMWDS entry.

Hostapd used the isolated bridge, `wds_sta=1`, the same `wds_bridge`, `multi_ap=1`, `sae_pwe=1` and `ieee80211w=2`. Root QSDK VIF readbacks were `map=1`, `MapBSSType=64` and `wds=1`. Relay readbacks were `map=1`, `MapBSSType=128`, `wds=1` and four-address mode enabled. The relay's supplicant needed H2E enabled and its Linux station MAC to match the address transmitted by the firmware. The Multi-AP IE exchange belongs to association. A scan cache alone cannot verify it. [Upstream hostapd Multi-AP description](https://android.googlesource.com/platform/external/wpa_supplicant_8/+/refs/heads/main/hostapd/README-MULTI-AP)

## Restoration

After the bounded trial, the root AP, per-station link, test bridge and prefix disappeared. The original 5745/80 stock AP, Ethernet route, boot ID, daemon PID and working 6 GHz path were verified. The temporary tool SHA-256 was `cc3aa6c29416ad1722fb6d3126ceb32d4c6e5b09eaceb422d93aad81bf41d445`; the tool unit tests passed on the ARM64 T2. The fixture exercised an opt-in native backhaul on this QSDK build. Production daemon installation, client roaming, throughput at higher TDMA limits, and other router firmware need separate qualification. [Root restoration receipt](evidence/t2-native4-root-2026-11-29/restored.txt)

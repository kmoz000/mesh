# Standalone root AP BSS on the spare 2.4 GHz radio

The root T2 added a socket-owned AP interface on phy0, verified its kernel creation reply against multicast and sysfs, and started standalone hostapd with a fresh private SAE credential and required PMF. On the first attempt the random hex VIF name timed out at creation. The original stock interface list and source-specific fallback remained intact. The successful retry used the shorter alphabetic QSDK VIF naming convention already used for admission.

| Root BSS readback | Result |
| --- | --- |
| Disposable interface and BSSID | capkjlidapn1, 06:03:7f:12:15:15 |
| Frequency and beacon interval | 2417 MHz, channel 2, 20 MHz, 100 TU |
| hostapd state and key management | ENABLED, SAE |
| PMF and bridge | Required by rendered config, VIF had no bridge master |
| Fallback before and after | Source 10.98.98.1 reached 10.98.98.2 over br-lan |
| Root post-trial | Stock ath0 ENABLED on 2417 MHz, original boot f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35 and daemon PID 1632 |

The smoke test verified start, readback and stop with the original stock channel. A paired run supplies a tmpfs-only 0600 credential, uses the isolated AP as an IPv4 endpoint and checks the reported source route throughout the bounded association window. The smoke run alone supplies no station association or TCP receiver result.

## Paired station authentication

During the first paired run, the relay discovered the trial BSSID at −19 dBm and never reached its connected state. Root hostapd reported a departure for 06:03:7f:12:83:83 while the relay Linux station had a different configured address. The second run set the station address to the firmware-observed address after checking both routers for collisions.

The root enabled capmipmbbbf1 with BSSID 06:03:7f:12:15:15 on 2417 MHz. Its private hostapd log recorded SAE authentication (auth_alg=3), association, AP-STA-CONNECTED and completion of the WPA pairwise key handshake. The observed departure carried reason code 8. The route from 198.18.88.1 to 198.18.88.2 resolved directly over capmipmbbbf1. The relay recorded receiver TCP goodput of 30.139 Mbit/s toward the root and 29.880 Mbit/s toward the relay on the isolated 20 MHz 2.4 GHz link. These runs used a router as the station. [Paired trial evidence](t2-isolated-24ghz-client-2026-11-29.md)

After the 75-second window, a separate SSH readback verified that the trial interface, /30 address and route, standalone hostapd and private staging directory were gone. The stock AP remained enabled on 2417 MHz with its original beacon interval, source-specific backhaul probe succeeded, and the original root boot and daemon PID matched the smoke run.

# Cross-AP client roaming on OpenWrt simulated radios

The ARM64 OpenWrt 24.10.4 guest ran Linux 6.6.110, mac80211_hwsim and wpad-openssl. Three independent PHYs each occupied a separate network namespace. The root AP and relay AP served the same 2412 MHz SSID over WPA3-SAE with required protected management frames. A veth pair linked their LAN bridges. The third radio belonged exclusively to the client, which had one IP address on sta0 and no wired interface. The traffic endpoint was the IP on the root's bridge. Association with the relay therefore exercised both simulated Wi-Fi and the bridge between APs.

The final ten requests used the ARM64 `cameshd client-roam` binary with SHA-256 `5301cc7e885c2fec9e6cd41e8455f1073b9da47767bee06a994db945765c61ae`. Each source AP learned its peer's actual neighbor report. From the source namespace the controller requested one specific target BSSID over the hostapd control socket. A monitor recorded the client's BTM response and target. The test independently checked the WPA supplicant's negotiated SAE, required PMF and completed target BSSID, plus the target hostapd's authorized and MFP flags for the client's MAC. A separate IP echo checked end-to-end delivery before each request and after authorization.

| Campaign | Requests | Accepted client BTM responses | Target authorized within observation | Subsequent dedicated service reply |
|---|---:|---:|---:|---:|
| Direct hostapd, first run | 10 | Observer absent | 9 | Unmeasured |
| Direct hostapd, with BTM observer | 10 | 10 | 10 | Unmeasured |
| cameshd with short polling limit | 4 | 4 | 3 | 3 |
| cameshd with declared 5 s authorization bound | 10 | 10 | 10 | 10 |

The short product trial stopped after its fourth request. The client accepted that request, missed the 2.54 s observation window, then appeared on the requested target. The next attempt's source verification therefore failed. The initial direct hostapd campaign also timed out on its tenth request. The final campaign made five moves each way with no forced disassociation or manual client roam. Request to confirmed authorization ranged from 1.43 to 2.65 s (median 1.50 s). Request to a separately verified service reply ranged from 2.25 to 3.53 s (median 2.305 s). These are polling and active-probe observations, including userspace scheduling.

A persistent ICMP socket bound to sta0 and 198.18.40.2 probed 198.18.40.1 every 50 ms for 60 s. Of 1,200 scheduled requests, 1,200 transmitted and 851 returned within the 1 s receive window. The longest interval between actual replies was 3.316 s. The guest missed 0 send deadlines and observed 201 replies after the deadline. The raw timestamps include guest scheduling and the 10 ms uptime-anchor uncertainty. This trace shows interruptions during otherwise successful transitions.

The fixture exercises hostapd, wpa_supplicant, the actual daemon subcommand, Linux bridging and the simulated radio data path. It provides no physical-radio, client-vendor, RF-range or fast-transition qualification. Its operator-selected targets do not measure autonomous selection or a learned policy.

Run `tools/vlab/vlab.py setup`, then `tools/vlab/vlab.py client-roam --dispatch cameshd --json roam.json` using a tree with the dispatcher, or pass `--bin /path/to/linux-arm64/cameshd`. Use `--dispatch hostapd` to drive the reference AP interface directly. The command saves per-request receipts, AP responses and the complete compressed traffic trace. It exits unsuccessfully if any request, observed target authorization, BTM acceptance, bracketing traffic evidence or post-move service check fails.

Each captured campaign includes a receipt and the raw per-packet records in the adjacent gzip file. [Direct initial](evidence/openwrt-client-roam/baseline.json) · [Direct with observer](evidence/openwrt-client-roam/verified.json) · [Short product trial](evidence/openwrt-client-roam/product0.json) · [Five-second product trial](evidence/openwrt-client-roam/product-final.json)

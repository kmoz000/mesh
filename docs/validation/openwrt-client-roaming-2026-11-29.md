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

## Client-measured selection

The conditional command used the client and source hostapd socket as inputs.
It discovered the other AP from hostapd's neighbor database and asked the
protected station for fresh passive 802.11k beacon reports for both BSSIDs.
The minimum gain was 6 dB. With equal simulated transmit settings the serving
RCPI was 160 and the command held the association. Reducing the serving
simulated AP's transmit power changed the client's readings to 120 versus
160, a 20 dB advantage for the other AP. The client accepted the invitation,
authorized on the expected BSSID and answered a source-bound service probe
within 1.900 seconds of the power-change command. This was one decision in
each condition on three hwsim radios. [Measured decision receipt](evidence/openwrt-client-roam/measured-gain.txt)

To reproduce in the isolated guest, install the candidate binary at
`/root/cameshd`, run `sh client-roam.sh up`, then `sh client-roam.sh quality`
and `sh client-roam.sh down`. Each AP needs its peer's same-ESS neighbor
record. The source verifies the authorized client's protected association.
Missing client measurement support or inconclusive measurements withhold
the measured invitation. hostapd supplies radio measurements through
`REQ_BEACON` and `BEACON-RESP-RX`. [Upstream hostapd control implementation](https://android.googlesource.com/platform/external/wpa_supplicant_8/+/refs/heads/main/hostapd/ctrl_iface.c) · [Upstream radio measurement handling](https://android.googlesource.com/platform/external/wpa_supplicant_8/+/refs/heads/main/src/ap/rrm.c)

## Autonomous controller and agent trials

In the same three-radio OpenWrt guest, each role ran as a normal daemon with
`WMESH_STEERING=1` and `WMESH_STEERING_INTERFACES=ap0`. The two AP namespaces
had separate hostapd sockets. Each had the peer in its neighbor database.
The client had been associated for at least 60 seconds. Lowering only the
serving simulated AP's transmit power gave the other AP a 20 dB advantage
in the client's beacon reports. Neither run supplied a target to cameshd.

| Serving daemon | Client moved to | BTM status | Replies within 1 s | Longest consecutive run missing the deadline |
| --- | --- | ---: | ---: | ---: |
| Controller | Relay AP | 0 | 474/500 | 26 probes at 50 ms |
| Agent | Root AP | 0 | 674/700 | 26 probes at 50 ms |

In each direction the target AP confirmed SAE/PMF authorization, the station
reported the expected BSSID and three subsequent source-bound service pings
succeeded. In each probe record 24 replies arrived late and the scheduler
missed zero sends. The daemon's BTM counters alone cannot establish service
recovery. These two runs exercise client steering on virtual radios.

The controller ran build `acb3189b724abc7c0a3b57d19cf033e845903dc7b2426e130c6e50a5ecc08a1d`.
The agent ran the final capability-checked build `247a6a8357882da48fba8a59c7fc53282ccc92746b88a0c878803b1df770ca78`.
[Controller observations](evidence/openwrt-client-roam/controller-auto.txt) ·
[Controller probes](evidence/openwrt-client-roam/controller-auto-probe.json.gz) ·
[Agent observations](evidence/openwrt-client-roam/agent-auto.txt) ·
[Agent probes](evidence/openwrt-client-roam/agent-auto-probe.json.gz)

## Over-the-air FT-SAE and stale peer state

The published alpha.5 ARM64 binary (SHA-256 `9ecb9e41c4730d2d803de84ccf311f7fb929376e10685371cfca9480bff16c84`) sent protected transition suggestions on two bridged OpenWrt APs in separate namespaces. Each used FT-SAE, required PMF, one mobility domain and reciprocal R0KH/R1KH configuration. FT over the distribution system was disabled. The station's negotiated key management, the destination AP's authorized/MFP flags, its fresh `auth_alg=ft` event for that station and a separate source-bound service probe established each completed move.

| Ten rapid requests | Confirmed FT moves with service | Request to confirmed authorization, successful moves | Longest reply gap | Replies within one second |
| --- | ---: | ---: | ---: | ---: |
| Leave both APs' station tables untouched | 4/10 | 270–450 ms | 3.063 s | 1,117/1,200 |
| Remove the old AP's stale local peer after confirming service at the target | 10/10 | 240–350 ms | 1.352 s | 1,155/1,200 |
| Fresh setup, same verified stale-peer cleanup | 10/10 | 300–530 ms | 1.474 s | 1,151/1,200 |

With the original behavior, both APs still reported the client authorized after a verified handoff. In the comparison, the lab checked the client's current BSSID, the destination's protected authorization and the source-bound reply. It then removed the stale record on the old AP using hostapd's local-only `tx=0` control. Each subsequent invitation followed the same 300 ms dwell. These back-to-back handoffs stress return to a recently visited AP. The fixture can see both APs and the independent client. The daemon does not enable cross-node peer removal on physical networks.

Reproduce with `python3 tools/vlab/vlab.py client-roam --dispatch cameshd --akm FT-SAE --json baseline.json`, then repeat with `--prune-source --json prune.json`. The runner returns failure when any request lacks a matching successful FT event, authorization or service. [Baseline events and metrics](evidence/openwrt-client-roam/ft-sae.json) · [Local cleanup events and metrics](evidence/openwrt-client-roam/ft-sae-prune.json)

The [fresh-setup repeat](evidence/openwrt-client-roam/ft-sae-prune-repeat.json) used the committed runner. All ten accepted moves completed with target FT authentication and source-bound service.

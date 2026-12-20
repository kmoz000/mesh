# Protected 802.11v transition on a T2, 29 November 2026

One AP-initiated invitation caused the relay client to attempt the selected BSSID. The target completed SAE authentication and accepted reassociation, but its four-way handshake timed out. Client traffic on the target and a successful roam remain unverified. The campaign stopped after that invitation.

The two disposable APs shared one root T2 radio at 2417 MHz, 20 MHz and a private bridge. The station ran on a second T2. Both BSSes required SAE and PMF, advertised BSS transition support and exposed an 802.11k Neighbor Report. Each source had its peer's same-SSID self-report with preference 255. The authorized client on source B had MFP and advertised BTM support (extended capabilities byte 3, bit 3). The root saw client TCP SYN and SYN-ACK packets on B immediately before the invitation.

The ARM64 cameshd SHA-256 was `5301cc7e885c2fec9e6cd41e8455f1073b9da47767bee06a994db945765c61ae`. Its `client-roam` command requested B to A using the source's target-neighbor entry. Hostapd accepted the command and sent a WNM action frame with encryption enabled, request mode 0x03, dialog token 1 and disassociation timer zero. The root did not record a BTM response status code. The target received SAE confirmation and a reassociation request, sent EAPOL message 1 four times and received no message 2. Its disconnect reason was 15 (four-way handshake timeout).

| Root monotonic seconds | Observed event |
|---:|---|
| 309451.36 | Source B authorized the station |
| 309473.60 | cameshd invoked B to A |
| 309473.66 | Source B disconnected |
| 309478.27 | Source B reauthorized the station |
| 309478.85 | Source B disconnected again near the relay station fixture deadline |

The 4.61 seconds between source disconnect and source reauthorization describe a return to the original BSSID. Target connection time, cross-node roaming and sustained target service cannot be inferred. The station stayed under its independent cleanup deadline throughout this attempt.

Both root test APs, bridge, route, temporary executables and credential stages were removed. Root ath0 read back on 2417/20, Ethernet carrier was up, the bound management route to the relay used eth0 and the stock backhaul probe passed.

[Root neighbor rows, authorized station flags, cameshd receipt, hostapd events and final device readback](evidence/t2-protected-btm-root/session.txt)

## EAPOL capture control

At 23:49 UTC a fresh unpinned station associated to B. Both ends had packet-socket captures armed before association. Each filter matched the station's EAPOL-Key message type and used a 21-byte snapshot, ending at the Key Information field. The AP's hostapd control path recorded M1, M2, M3 and M4. The tested AP and station Ethernet netdev captures counted zero for every message type. This positive control shows those capture points could not resolve whether the target's M1 reached the station or whether the station sent M2 in the preceding BTM attempt. The team ended this diagnostic before issuing another invitation and restored the fixtures.

[Root capture counters, control-port events and cleanup](evidence/t2-protected-btm-root/handshake-control.txt)

## Alternate EAPOL transport

An isolated follow-up set `driver_params=control_port=0` on the two test APs and used a standalone client supplicant with secret logging disabled. QSDK hostapd acknowledged the driver parameter. SAE, required PMF and the original station MAC remained in use. Both APs accepted an initial SAE association. Through 23:56:39 UTC the AP Ethernet captures counted eight M1 messages on each BSSID and no M2, M3 or M4. Hostapd reported reason 15 on both interfaces. The relay's supplicant recorded M1 reception and attempted M2 transmission. These observations locate the missing exchange between client-side send and AP-side receive; they do not establish the over-the-air outcome of those transmissions. No source BSS authorized the client, so the trial ended before an invitation or TCP service test. The stock control-port configuration remains the tested working choice for cold WPA3 association here.

[AP settings, per-BSSID EAPOL header counts, hostapd readback and root cleanup](evidence/t2-protected-btm-root/packet-eapol.txt) · [Upstream nl80211 control-port parameter implementation](https://chromium.googlesource.com/chromiumos/third_party/hostap/%2B/f1e9b5086718ad567dc40e3d5a1456534d51749f/src/drivers/driver_nl80211.c)

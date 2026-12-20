# Root-side evidence for the T2 same-radio handoff trial

On 29 November 2026 two temporary root AP VIFs on phy0 served a T2 station over 2417 MHz at 20 MHz. The kernel advertised up to 17 APs sharing one operating channel. The existing stock AP remained enabled on that channel. A new bridge contained only the two test ports and hosted 198.18.88.1/30. The station connected as 06:03:7f:12:83:83. Its independent ARP and TCP measurements are in the [station handoff record](t2-isolated-bssid-handoff-2026-11-29.md).

| Root observation | Result |
| --- | --- |
| Concurrent test BSSIDs | A 06:03:7f:12:15:15 and B 0a:03:7f:12:15:15 |
| Ordinary SAE, target-pinned reassociation | In each direction the new AP transmitted EAPOL message 1/4, reached the retry limit, then authorized a fresh association with PMF. The Linux bridge learned the new port before the four-way exchange recovered. |
| Full disconnect, pin, reconnect | Both targets authorized the station with MFP. Root bridge forwarding entries followed the station to the selected port in each direction. |
| FT-only AP profile | A shared foreground hostapd advertised FT-SAE as the sole AKM on both BSSes. Both required PMF, shared mobility domain c9db and had explicit reciprocal R0KH/R1KH entries, PMK-R1 push, and FT over DS disabled. The authenticator logged PMK-R1 pushes. |
| FT-only station switching | Both target APs eventually authorized with MFP. Root received SAE authentication (algorithm 3) and open-system authentication (algorithm 0) during the run. The capture contained no FT authentication (algorithm 2). The exchange therefore provides no over-the-air 802.11r transition timing. |

## Explicit FT-over-DS

The last paired window set FT over DS to one on both test BSSes, shared mobility domain 0d1e and kept FT-SAE as the sole AKM with PMF required. The station completed its initial association to B. Root hostapd received a 192-byte FT Action Request (category 6, action 1) from the test station to B at 2417 MHz. The next applicable AP event was `Dropped unprotected Robust Action frame from an MFP STA`. A received no target association during the nine-second station observation. The root log establishes how the AP/driver classified the request. An independent over-the-air capture would be needed to distinguish a station transmit error from incorrect receive metadata. No FT-over-DS handoff or traffic recovery time was recorded.

Initial FT startup without an explicit bridge failed with a missing interface during the RRB L2 socket lookup. Providing the verified temporary bridge in both hostapd configs fixed startup. The implementation uses the [hostapd mobility domain and key-holder configuration](https://android.googlesource.com/platform/external/wpa_supplicant_8/+/refs/heads/master/hostapd/hostapd.conf).

The controller used a unique root-owned staging directory in tmpfs, verified the bridge MAC and ifindex, and retained separate kernel receipts for each AP interface. Each test had a bounded AP lifetime and an independent bridge cleanup timer. On final readback the stock AP, source-specific backhaul reachability and root daemon were intact and the disposable endpoint, bridge and AP interfaces were gone.

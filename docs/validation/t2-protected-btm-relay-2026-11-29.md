# T2 protected 802.11v BTM relay observation, 29 November 2026

## One AP-initiated invitation

Root `.38` hosted two disposable same-SSID WPA3-SAE/PMF APs on its 2417
MHz/20 MHz phy0, BSSID A `06:03:7f:12:15:15` and BSSID B
`0a:03:7f:12:15:15`, with a private root endpoint `198.18.88.1/30`.
Relay `.39` temporarily aligned its otherwise idle phy0 AP to 2417 MHz
under an independent wired-SSH CSA rollback guard, then created a distinct
3-address managed test station `csta24` at `198.18.88.2/30`. Its production
6595 MHz backhaul and Ethernet management remained available.

The relay supplicant network had **no BSSID pin**. Its scan cache contained
both BSSIDs at 2417 MHz, each advertising SAE-H2E. The client selected
source B, reported `COMPLETED` with SAE and station MAC
`06:03:7f:12:83:83`, and its network required PMF (`ieee80211w=2`). Root
independently verified source authorization, MFP, client BTM extended
capability and source TCP SYN/SYN-ACK traffic before its single invitation.

Root's production `cameshd client-roam` sent one protected hostapd
`BSS_TM_REQ` from B to A. Hostapd accepted it; request mode was `0x03`,
disassociation timer `0`, dialog token `1`. Root saw no BTM response status
code. Its source B disconnected shortly after the request. Relay kernel
logs then showed `csta24` reassociating to target A and its VAP coming up
with A's BSSID, followed by a disconnect about four seconds later and a
connection attempt back to B. Root target A completed SAE and accepted
reassociation, but sent EAPOL message 1 four times without receiving
message 2; it ended the handshake with reason 15. Source B reauthorized
about 4.61 seconds after its earlier disconnect. **No completed target
association or target-side service was demonstrated.** A return to B is
not a successful roam to A.

The relay's 100 ms BSSID poller recorded only one row: this QSDK BusyBox
rejects fractional `sleep 0.1`, so that first timeline exited early. It
has been corrected to use `usleep 100000`. The source-bound TCP probe
started at the same second as the invitation, had 13 successes in 230
attempts, and continued after the station lease removed the address.
It has neither a clean pre-invitation baseline nor a fully covered target
transition and therefore supplies **no valid interruption duration**.
The kernel event excerpts, probe CSV and failed watch log are preserved in
[`relay-raw.tgz`](evidence/t2-btm-2026-11-29/relay-raw.tgz).

The independent root record is
[`t2-protected-btm-root-2026-11-29.md`](t2-protected-btm-root-2026-11-29.md)
(root commit `55990f5`). This is a client on one T2 moving between two BSSes
on **one root T2 radio**, not a client physically roaming between mesh
nodes.

## One instrumentation diagnostic, no second BTM

A second protected AP pair was prepared only to answer whether relay
packet capture could see EAPOL message 1 arriving or message 2 leaving.
Before enabling the relay station network, four `tcpdump` processes with
snaplen 21 and Ethernet EAPOL key-info filters were armed on `csta24` for
M1, M2, M3 and M4. They wrote decoded header summaries only; no raw frame,
key payload or credential was stored. The station initially reached SAE
`COMPLETED` on B. Root independently observed the positive-control initial
M1→M2→M3→M4 exchange, while **all four relay packet-socket filters
reported zero packets received**. Root's own libpcap view of the AP netdev
also missed those initial control frames. This capture path cannot answer
whether relay received target M1 or sent M2 in the first trial. No second
BTM invitation was sent. The relay's final station status before cleanup
had fallen back to `SCANNING`; no sustained diagnostic client service is
claimed. Header-only filter receipts are in
[`relay-eapol-negative.tgz`](evidence/t2-btm-2026-11-29/relay-eapol-negative.tgz).

## Restoration and limit

The relay removed `csta24`, its temporary address and private SAE file.
The independent CSA guard restored stock `ath0` to 2462 MHz/20 MHz,
`ENABLED` with zero clients. Ethernet carrier remained `1`; the production
backhaul route remained on `wmbhsta0`; boot ID and wireless configuration
hash matched the preflight values. Root's separate guard removed the two
private APs and bridge. The missing target M2 remains an unresolved
client-side key-exchange question; the available evidence must not be
reported as a fast or successful 802.11v roam.

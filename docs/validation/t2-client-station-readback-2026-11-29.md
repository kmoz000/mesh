# T2 local AP/STA readback smoke test

On 29 November 2026, a temporary ARM64 candidate binary was staged on root
T2 `G1TK7EY000506` only. The command read the existing `wmbh0` AP and its
associated relay station. It did not send BTM, change radio or route state,
restart a service, or install a daemon. This validates a parser/provenance
path on the backhaul AP, **not client roaming** or a client-serving `ath*` BSS.

Initial read-only state: root boot ID
`f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35`, installed daemon SHA-256
`921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647`,
`wmbh0` ifindex 61 with BSSID `02:03:7f:12:dd:df`, and associated relay
station `00:03:7f:12:1b:1b`. Its socket was
`/var/run/hostapd-wifi2/wmbh0`.

The first build (SHA-256
`8703c12e2dccdc06280e48f947b56e07f33b8ed4a7c8a0ffdbb527643c7f4a48`)
failed closed with `client AP or station identity incomplete or stale`.
Filtered `hostapd_cli STATUS`/`GET_CONFIG` readback showed exact BSSID, SSID,
frequency and SAE but omitted `ieee80211w`; exact `STA` flags included
`[AUTH][ASSOC][AUTHORIZED][MFP]`. The code was changed to use the existing
root-owned private config and owner-marker check to complete PMF only for
this wmeshd-owned AP. Platform-owned client APs cannot borrow that proof.

The second build (SHA-256
`50523ef78ca60782bf0ab15a1718f4dfe6a1070dd4e6908011f08b1d3f19ef6f`)
returned the [exact JSON readback](evidence/client-station-nov29/root-positive.json):
the expected station and BSSID, SSID `wmesh-bh`, AP AKM `SAE`, AP PMF 2,
6595 MHz, the socket path, ifindex and root boot ID. A nonexistent unicast
station returned [exit 1](evidence/client-station-nov29/root-negative.txt)
with `exact client station unavailable`.

Both temporary binaries and the compressed transfer file were removed.
The [final readback](evidence/client-station-nov29/root-final.txt) retained the
same boot ID, installed daemon hash, AP BSSID and associated relay station;
no `/tmp/wmeshd-client-station-smoke*` file remained. These captures were
transcribed from the read-only SSH terminal output; the JSON line preserves
the tool output exactly. The hostapd filter did not print credential fields.
The retained text and JSON files are listed in the
[SHA-256 manifest](evidence/client-station-nov29/SHA256SUMS).

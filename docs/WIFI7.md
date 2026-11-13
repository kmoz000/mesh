# Wi-Fi 7 backhaul qualification

WantasticMesh leaves PHY generation negotiation automatic when it creates a
new SAE network. It does not set `disable_eht`, `disable_he`, or a Wi-Fi 6
ceiling. Upstream wpa_supplicant defaults `disable_eht=0`: EHT is enabled when
supported by the local implementation and peer. Unsupported vendor builds
cannot be made EHT-capable by adding a configuration flag.

The observed `wmesh-bh / 6595 MHz / 160 MHz / 802.11ax` UI label alone does not
prove the association is HE. In the supplied view it was marked “Probable”.
The repo's earlier November 2 device acceptance record reports EHT160 on the
STA and `MODE 11BEA_EHT160 4x4` in the AP station table. That is historical
Wi-Fi 7 evidence on these T2s; the current association and replacement pure-Go
build still need readback. A firmware, interface, or UI change can explain a
different observation and must be investigated before changing radio settings.

## Read current connection evidence

```sh
wmeshd backhaul status -if wmbhsta0
```

The CLI now prints `negotiated PHY` from the running supplicant's STATUS
`wifi_generation` field, along with frequency and pairwise cipher. Values
4/5/6/7 map to 802.11n/ac/ax/be. A missing, unrecognized, or non-associated
value remains unknown. In particular, 6 GHz, 160 MHz, close spacing, high RSSI,
and a 600 Mbit/s PHY rate cannot establish EHT by themselves. EHT can operate
at 160 MHz; 320 MHz and active MLO are separate capabilities to verify.

On vendor builds without `wifi_generation`, gather independent station data:

```sh
wpa_cli -p /var/run/wpa_supplicant -i wmbhsta0 status
iw dev wmbhsta0 link
# On the AP, using the associated station MAC from the authenticated table:
iw dev wmbh0 station get <station-mac>
wlanconfig wmbh0 list sta
```

Interpret vendor `11BE...EHT...` association modes and standard EHT-MCS/NSS
readback as connection evidence. Preserve output from both sides, interface,
BSSID, timestamp, driver/firmware revision, width, and security. A missing EHT
field on an old iw build is absence of telemetry, not proof that EHT is off.
Do not collect or publish credentials from full hostapd/supplicant configs.

If current association readback confirms HE, inspect the root AP's effective
EHT enablement and driver capability for that exact vdev before planning a
change. Check local STA support and peer compatibility. Changes to the live
backhaul require management continuity and rollback. The daemon does not
force unsupported 320 MHz, change vendor radio modes, or infer MLO from an
interface name. The existing SAE/CCMP configuration previously established
EHT160 on T2, so the cipher is not changed speculatively.

## Benchmark evidence

Use actual wired-endpoint traffic across the RF path for goodput and latency;
record PHY rates separately. The UI's approximate “MAC efficiency” capacity
and estimated distance are not throughput measurements. Short physical
spacing does not identify the PHY generation. Compare HE/EHT with identical
bandwidth, spatial streams, channel, power, traffic and RF conditions, and
report the negotiated generation during each run.

## Sources

- [Upstream-derived wpa_supplicant configuration](https://android.googlesource.com/platform/external/wpa_supplicant_8/+/refs/heads/main/wpa_supplicant/wpa_supplicant.conf): `disable_eht` default.
- [wpa_supplicant STATUS implementation](https://android.googlesource.com/platform/external/wpa_supplicant_8/+/refs/heads/main/wpa_supplicant/ctrl_iface.c): `wifi_generation` derives from connection HT/VHT/HE/EHT flags.
- [Recorded device results](DOCUMENTATION.md#test-results): historical EHT160 test; current pure-Go adapter qualification remains pending.

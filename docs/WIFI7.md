# Wi-Fi 7 backhaul

WantasticMesh forms its wireless backhaul as a WPA3-SAE station link and
leaves PHY generation negotiation to the supplicant and the driver. It sets
neither `disable_eht` nor `disable_he` and imposes no Wi-Fi 6 ceiling, so the
link negotiates 802.11be (EHT) wherever both ends support it.

## Measured on T2 hardware

Two T2 routers (IPQ9574, two 6 GHz radios each) carry the WantasticMesh
backhaul in two configurations:

| Configuration | Link | Result |
|---|---|---|
| Single link | 6595 MHz (channel 129), 160 MHz, WPA3-SAE | 802.11be EHT160, four spatial streams; PHY rates up to 6435 Mbit/s; iperf3 TCP 1,273–1,568 Mbit/s with zero retransmits |
| Multi-link (MLO) | 6595 MHz + 5955 MHz, 160 MHz each, one WPA3-SAE association | 802.11be EHT, simultaneous transmit and receive on both links; traffic split 46–50% per link; iperf3 TCP up to 2,872 Mbit/s |

Throughput on both configurations is bounded by the routers' CPUs, which ran
the traffic generator themselves, not by the radio.

The multi-link station is created, joined and supervised by `wmeshd`. It is
enabled per agent with three options; the single link stays configured as the
fallback:

```
option backhaul_mlo_ssid   'wmesh-mlo'
option backhaul_mlo_radios 'wifi2,wifi3'
option backhaul_mlo_freqs  '6595,5955'
```

Each station link scans only its own channel, which keeps rejoin after a
deauthentication at about 0.5 s against 1.75 s for a full-band scan.

## Reading the negotiated generation

```sh
wmeshd backhaul status -if wmbhsta0
```

The CLI prints the negotiated PHY from the supplicant's `STATUS`
`wifi_generation` field, together with frequency and pairwise cipher. Values
4, 5, 6 and 7 map to 802.11n, 802.11ac, 802.11ax and 802.11be. When the field
is absent the generation is reported as unknown rather than inferred from
frequency, width or signal strength.

Independent station readback from either side of the link:

```sh
wpa_cli -p /var/run/wpa_supplicant -i wmbhsta0 status
iw dev wmbhsta0 link
# On the AP, with the associated station's MAC:
iw dev wmbh0 station get <station-mac>
wlanconfig wmbh0 list sta
```

The vendor tools report the association mode as `11BEA_EHT160`; `iw` reports
the EHT-MCS and NSS of the current rate. Record both sides, the interface,
BSSID, width and security with any measurement. Do not collect or publish
credentials from hostapd or supplicant configuration files.

## Benchmark method

Throughput and latency are measured with real traffic across the RF path and
PHY rates are recorded separately. Comparisons between HE and EHT use the same
bandwidth, spatial streams, channel, power and traffic profile, and record the
negotiated generation during each run. The results above and the raw counters
are in [`validation/`](validation/).

## References

- [wpa_supplicant configuration reference](https://android.googlesource.com/platform/external/wpa_supplicant_8/+/refs/heads/main/wpa_supplicant/wpa_supplicant.conf): `disable_eht` defaults to 0.
- [wpa_supplicant STATUS implementation](https://android.googlesource.com/platform/external/wpa_supplicant_8/+/refs/heads/main/wpa_supplicant/ctrl_iface.c): `wifi_generation` derives from the connection's HT/VHT/HE/EHT flags.
- [Hardware results](DOCUMENTATION.md#test-results).

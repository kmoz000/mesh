# T2 candidate discovery readback — 28 November 2026 UTC

Read-only control-socket queries on the two live v0.1.0 T2 routers established
which identity fields can be obtained without touching radio configuration.
No scan was triggered and no service or association was changed.

- Root hostapd `STATUS` on `wmbh0` reported BSSID
  `02:03:7f:12:dd:df`, SSID `wmesh-bh`, frequency 6595 MHz, and one associated
  station. `GET_CONFIG` reported WPA2/SAE and CCMP. It did not expose a PMF
  field in the filtered readback, and `GET ieee80211w` returned `FAIL`, so the
  candidate parser must record PMF as unknown unless corroborated by another
  trusted source.
- Relay supplicant `STATUS` reported `wpa_state=COMPLETED`, the same BSSID and
  SSID, 6595 MHz, `key_mgmt=SAE`, and `pmf=2`.
- Relay `SCAN_RESULTS` listed only that current BSSID. Its cached BSS detail
  showed `age=2375` seconds. An active association does not make a cached scan
  record fresh. A planner must use the current association status separately
  and reject an old BSS entry as an alternate candidate.

This pair supplies no alternate parent for a physical switch test. Candidate
discovery code must first prove its freshness and security checks using
fixtures, then test whether a real scan can run without disrupting the active
160 MHz backhaul. A third router and an external client remain necessary for
alternate-parent and two-hop traffic qualification.

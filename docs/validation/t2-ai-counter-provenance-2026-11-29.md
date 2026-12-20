# T2 AI counter provenance, 29 November 2026

Read-only inspection of relay `G1TK7EY00023A` on the existing 6595 MHz,
160 MHz single-link parent used the exact associated BSSID
`02:03:7f:12:dd:df`. No radio, route, service or daemon setting was changed.
A temporary ARM64 `nlprobe` binary was run from `/tmp` and removed.

The new `nlprobe --station-json wmbhsta0 02:03:7f:12:dd:df` uses the same
nl80211 exact-peer GET_STATION path as the daemon. It returned ifindex 121,
signal −42 dBm, TX rate 1,987.2 Mbit/s and RX rate 730 Mbit/s, but
`tx_duration_available=false`, `rx_duration_available=false`, and
`survey_available=false`. A zero duration value was **not** reported. The
[exact JSON line](evidence/ai-counter-nov29/exact-peer.json) is retained with
SHA-256 `389cc6e4d8300a9c81b313949a8cc365e0daee146ed8b2d2993e96472784cae0`.
Stock `iw dev wmbhsta0 station dump` and `iw dev wmbhsta0 survey dump`
returned no rows, while `iw dev wmbhsta0 link` independently confirmed the
same BSSID, SSID `wmesh-bh`, 6595 MHz and signal −42 dBm. The rate readings
are last-used PHY rates, not TCP goodput.

`athstats -i wifi2` exposed radio-wide packet/byte/retry counters but no
labelled peer TX/RX PPDU duration, channel busy time or channel noise fields.
`athstats -i wmbhsta0` returned a netlink `-22` error. The read-only
`/sys/kernel/debug/tdma_sta/wmbhsta0` entry exposed an **allocated slot time**
and queue counts; allocated scheduler time is not measured on-air TX/RX
duration. None of these can fill the absent model inputs without changing
their meaning.

The candidate now preserves raw survey presence flags from nl80211. The
on-device feature path and status survey list accept a survey only when the
driver reports frequency, noise, active time and busy time, with a valid
interval. A missing busy counter is never treated as a zero-busy channel.
The exact-peer JSON diagnostic reports each duration and survey availability
flag separately and omits unavailable numeric values.

This leaves V1 model eligibility and field accuracy unproven on this QSDK
firmware. The next model path is a separately trained reduced-feature V2
bundle after labelled captures across devices and a frozen device/time
holdout, plus opt-in shadow scoring and a deterministic fallback. Any native
QSDK airtime source must first prove its units, per-peer scope, monotonicity,
reset behavior and agreement with an independent traffic or PPDU counter.

# T2 alternate 5 GHz BSS: read-only eligibility audit

On 29 November 2026 at 06:32–06:34 UTC, the two installed T2s were queried
without a new scan, reassociation, interface change or daemon change. Root
`.38` retained boot `f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35`; relay `.39`
retained boot `ca6c9a17-1b59-4e82-9844-dee69d2c5a70`. The relay remained
`COMPLETED` on root BSSID `02:03:7f:12:dd:df` at 6595 MHz with SAE and
PMF required; its source-bound route to `10.98.98.1` used `wmbhsta0`.

## Exact candidate and radio compatibility

| Readback | Root 5 GHz BSS | Relay current backhaul STA |
| --- | --- | --- |
| Interface and radio | `wmbh1`, ifindex 50, wiphy 2 | `wmbhsta0`, ifindex 121, wiphy 3 |
| Operating state | hostapd `ENABLED`, AP, zero stations | `wpa_state=COMPLETED`, managed STA |
| BSSID and channel | `06:03:7f:12:41:41`, 5745 MHz / 80 MHz | `02:03:7f:12:dd:df`, 6595 MHz / 160 MHz |
| Network security | `wmesh-bh`, SAE, CCMP, `sae_pwe=2`, `ieee80211w=2` | `wmesh-bh`, SAE, PMF `2` |
| Forwarding | `wmbh1` is a member of root `br-lan` | relay route to root uses `wmbhsta0` |

Root `wmbh1` has its own hostapd process and `/tmp/run/wmeshd-root-ap-wmbh1/owner`
marker (`phy2:wmbh1`). Its current BSSID and security came from the exact
hostapd socket; the owner-only config supplied PMF and SAE PWE flags without
exposing the passphrase. Root `wmbh0` is another BSS of **the same physical
root node**, so changing between them would be a band/BSS fallback, not an
alternate-parent node switch.

The relay's `iw phy phy3 info` enumerated 6535–7015 MHz entries and **no
5745 MHz** entry. Its existing `wmbhsta0` therefore cannot associate with
root `wmbh1`. Cached `wpa_cli scan_results` for `wmbhsta0` listed the current
6595 MHz `wmesh-bh` BSSID but no 5 GHz `wmbh1` row; this cache alone does not
measure whether the 5 GHz signal reaches the relay. The relay's separate
phy2 does list 5745 MHz, but `ath1` is already an AP at 5580 MHz/80 MHz on
that PHY. Its advertised interface combination permits only **one channel**
across AP and managed interfaces. A new 5745 MHz STA would require changing
or stopping that AP's current channel/service, so it is not an inert fallback
test on this configuration.

The router-side management addresses route through `wantastic0`. The earlier
[host-route audit](t2-mlo-management-route-audit-2026-11-29.md) found both
host SSH paths through tunnels, so this audit supplies no independent
host-reachable recovery path for a disruptive AP or STA change.

## Consequence and next guarded test

The 5 GHz BSS is **not an eligible target for the current managed backhaul
station**, even though SSID/security match. A band fallback would first need
an explicitly owned relay 5 GHz STA, a same-channel or separately scheduled
phy2 plan that preserves `ath1` service, exact root BSSID/SAE/PMF proof,
forwarding isolation, and a detached local rollback guard. Its management
path must be tested independently before changing either radio. A genuinely
alternate-parent trial additionally requires a third independently owned AP
node; root `wmbh1` cannot satisfy that release gate. No parent trial was
performed in this audit.

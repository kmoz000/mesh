# Linux 6.18 ML reconfiguration after abrupt non-association member loss

## Scope

Disposable Alpine aarch64 QEMU guest, Linux `6.18.65-0-lts` with its packaged `mac80211_hwsim` (`radios=2 channels=2 mlo=1`). AP and STA were on separate network namespaces over hwsim. Both hostapd and wpa_supplicant were built from upstream hostap commit `0ddd2aa450b1d6ca226e7d6eb18cd78a427b218d` with 802.11be enabled. The existing OpenWrt guest and physical T2 routers were untouched.

Two-link OWE and PMF association: AP MLD `02:00:00:00:00:00`, station MLD `02:00:00:00:01:00`, association link **0** at 2412 MHz, non-association link **1** at 2437 MHz. Before the fault, wpa_supplicant reported `COMPLETED`, both AP link controls listed the station as authorized, and 5/5 source-bound ICMP probes from station `wlan1` (`192.0.2.2`) to AP `wlan0` (`192.0.2.1`) succeeded.

## Intervention and result

With a 100-probe, 100 ms source-bound service stream running, `hostapd_cli -i wlan0 -l 1 raw DISABLE` returned `OK`. Immediately after, `wpa_cli -i wlan1 raw SETUP_LINK_RECONFIG delete=1` returned `OK`. Kernel uptime 425.406681 recorded `mlo: reconf: adding=0x0, removed=0x2`; uptime 425.514595 recorded the reconfiguration **timeout**, 107.914 ms later. The wpa `CTRL-EVENT-LINK-RECONFIG valid_links=0x1` came from local link invalidation and does **not** prove an AP response. No successful reconfiguration response was observed.

Service received only probes 0–9, all before the fault command. The stream ended at **10/100 received**; no post-fault response occurred. The shell clock printed only whole seconds, so the exact final-response-to-DISABLE interval is unavailable. wpa then logged an unprotected deauthentication indication, SA Query attempt, and local `CTRL-EVENT-DISCONNECTED` (reason 4). The later `ASSOCIATED` status was a fresh incomplete reconnect, not association continuity. After the fault, AP link 0 still listed original station `02:00:00:00:01:00` as `AUTH`, `ASSOC`, `AUTHORIZED`, and `MFP`; AP link 1 was `DISABLED`. Therefore surviving AP station state alone did not make this transaction succeed.

## Interpretation

This is a real exercised `ASSOC_MLO_RECONF` path on a supported kernel and hwsim, with an actual two-link association and service baseline. mac80211 can locally select the surviving link before transmitting the request, but this abrupt `DISABLE` trial did not obtain the required protected AP response within the kernel's 100 ms timeout and did not preserve service. It does not prove the operation impossible under every AP failure model or on QSDK. It does rule out claiming this tested stack already provides abrupt-member continuity.

Raw guest receipt: [`trial-evidence.tar.gz`](trial-evidence.tar.gz), SHA-256 `691f123fb0d9d7976da62e7073b3849bdfbe622e248547c333107bda93418f5b`. It contains before/after station and AP identity/status, command responses, full service stream, wpa debug log, kernel trace, and version strings.

Source context: Linux [`mlme.c`](https://github.com/torvalds/linux/blob/v6.18/net/mac80211/mlme.c) sets active links before sending and disconnects on `IEEE80211_ASSOC_TIMEOUT_SHORT` (HZ/10); hostapd [`ieee802_11_eht.c`](https://git.w1.fi/cgit/hostap/tree/src/ap/ieee802_11_eht.c) handles link reconfiguration requests on a live AP link; upstream [`test_eht.py`](https://git.w1.fi/cgit/hostap/tree/tests/hwsim/test_eht.py) proves planned link removal, a different fault model.

# T2 protected FT-SAE BTM relay trial — 2026-11-30

## Scope and result

Two disposable 2.4 GHz BSSIDs on root T2 `.38` used one SSID, FT-SAE only, required PMF, a common mobility domain (`fd6d` on the successful source run), and stock nl80211 control-port handling. An independent disposable station `csta24` on relay T2 `.39` used an unpinned FT-SAE profile. The client was associated to source A (`06:03:7f:12:15:15`), had target B (`0a:03:7f:12:15:15`) in its scan cache, and carried source-bound TCP to `198.18.88.1:5201` before one AP-initiated BTM invitation. This is a same-root two-BSSID mechanism trial, **not physical cross-node roaming**.

The station **accepted** the BTM invitation (response status `0`) and attempted target B. Target B did not authorize or carry client traffic. The station recovered on source A. The first contiguous TCP outage lasted about **6.3 s** between last success and first restored success (63 consecutive failed 100 ms attempts). This fails the fast roaming goal. Four additional isolated/later failures occurred in the 500-attempt stream; the full stream had 430 successes and 70 failures. A BTM acceptance or reassociation alone is not a service-roam pass.

## Evidence

- Before invitation, FT-SAE source A reached `COMPLETED` and the standalone client log observed RX M1, TX M2, RX M3, and TX M4. The first TCP attempts succeeded. The target B scan entry advertised FT/SAE and SAE-H2E.
- At Unix `1795997022.355320`, the relay sent BTM Response `status=0 reason=0` after choosing B at RSSI −19 dBm versus source A −20 dBm. It issued the target connect at `1795997022.355515`.
- The relay client log has **no RX M1 from B and no TX M2 to B** during this transition. The root peer reports B SAE authentication and reassociation, four transmitted M1 attempts, no M2, and no authorized event. See companion root report `docs/validation/t2-ft-sae-btm-root-2026-11-30.md` (root commit `a8ffcc7`).
- Relay B disconnected at `1795997026.596082`; source A again completed M1–M4 and `CONNECTED` at `1795997027.882339`. The 100 ms BSSID watcher never showed B in `COMPLETED`.
- TCP sequence 113 succeeded at `1795997022.357803278`; sequences 114–176 failed; sequence 177 succeeded at `1795997028.757517340`. Last-success to first-success is 6.400 s; first-failure to first-success is 6.300 s. Other failures were sequences 412, 455–456, and 496–499. These are reported separately from the BTM outage.

Raw safe evidence: [client events](evidence/t2-btm-ft-2026-11-30/events.safe), [BTM decision](evidence/t2-btm-ft-2026-11-30/btm.safe), [BSSID timeline](evidence/t2-btm-ft-2026-11-30/timeline.csv), [TCP probes](evidence/t2-btm-ft-2026-11-30/traffic.csv), [final status](evidence/t2-btm-ft-2026-11-30/final-status.safe). No password or raw key material is retained in these files.

## Control-port diagnostic before FT trial

In a separate disposable SAE/PMF attempt, root set `driver_params=control_port=0` on the two temporary AP instances. This caused **cold association failure** before any BTM invitation. Root could see M1 frames on the AP Ethernet netdev, but no M2. Relay standalone supplicant debug metadata recorded 22 RX M1 and 22 TX M2 actions, no RX M3 or TX M4, and five disconnects. That demonstrates the client supplicant tried to send M2, but does not prove a valid M2 reached the AP or identify the exact drop point. The stock control-port mode was restored for the FT trial. [Allowlisted client events](evidence/t2-btm-debug-2026-11-29/control-port0-client-events.txt) retain timestamps and message labels only.

The QSDK relay supplicant rejected `ft_over_ds=0` in both global and network config as an unknown field. We removed that unsupported station option; the root AP configuration explicitly disabled over-DS, and the station negotiated FT-SAE. No security setting was downgraded.

## Cleanup

The disposable station, source address/route, station debug/config and key file, temporary CSA guards, and test controls were removed. Relay ath0 returned to channel 11 / 2462 MHz / 20 MHz. Boot ID remained `ca6c9a17-1b59-4e82-9844-dee69d2c5a70`; `/etc/config/wireless` SHA-256 remained `23349427fff3536227ff4e4836fab23770efcd35d0fb786c42a1a4e313e4ae56`; `10.98.98.1` still routed via `wmbhsta0`; no `198.18.88.0/30` route remained. Root cleanup is independently documented in its companion report.

## Next gate

Diagnose why B's EAPOL M1 sent by root is not observed by the relay supplicant after BTM acceptance, using a bounded control-port/driver trace that can positively observe the source handshake first. Then repeat once with actual target authorization and source-bound service continuity. This trial does not support a roaming performance claim.

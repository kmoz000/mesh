# Managed SAE roaming regression on two T2s

Root .38 used the previously qualified isolated 2.4 GHz, 2417 MHz/20 MHz AP pair with WPA3-SAE and required PMF. A was `06:03:7f:12:15:15`, B `0a:03:7f:12:15:15`; the temporary bridge held only the two disposable AP VIFs and `198.18.88.1/30`. Relay .39 owned the managed client `06:03:7f:12:83:83` with `198.18.88.2/30` and a source-bound TCP connect every 100 ms to root TCP/5201. Root's stock 2.4 GHz channel was already 2417; the relay temporarily aligned its idle 2.4 GHz radio with a separate local rollback guard. Neither 5/6 GHz management radios nor production routes changed.

An initial setup window produced a successful source-bound TCP transfer, but the relay's channel guard expired before the managed monitor armed. The CLI refused the stale source state. **No BTM invitation occurred in that window.** Both sides restored their isolated state before retry.

| Candidate | BTM source→target | AP disconnect→target authorization | Matched root TCP gap | Root paired source/target connects | Outcome |
|---|---:|---:|---:|---:|---|
| Flat 900 ms SAE grace | 330925.84 A→B | 330925.90→330927.66 (1.76 s) | 2.684960 s | 117 / 194 | Target authorized, slower than prior SAE fallback |
| Status-aware SAE grace | 331210.84 A→B | 331210.91→331212.70 (1.79 s) | 2.632178 s | 107 / 205 | Target authorized, no material improvement |

Both target APs reported `[AUTHORIZED][MFP]` and carried matched client TCP SYN/SYN-ACK pairs. The root captures had zero kernel drops. The gap is between the final matched source reply and first matched target request; it is an over-air forwarding observation, not the relay's 80 ms application deadline. The relay independently reported 26 and 25 consecutive missed deadlines respectively, consistent with ~2.7 and ~2.6 seconds. These results do **not** establish the prior approximately 1.3-second SAE fallback performance. The second target stayed authorized for more than 42 seconds before the relay's planned cleanup; no unrequested move was seen.

Root raw event and per-BSSID packet files are in [evidence](evidence/t2-managed-sae-regression-root-2026-11-30/). The first AP pair was stopped before the second, and the second AP pair was stopped after relay station cleanup. The second root [restore receipt](evidence/t2-managed-sae-regression-root-2026-11-30/final-root-restore.txt) shows no private AP/bridge, original channel, eth0 carrier 1 and working 6 GHz source-bound backhaul. A final immediate-SAE fallback recheck is pending in a newly staged private pair; no result from that recheck is included here yet.

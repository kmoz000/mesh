# Integrated `cameshd managed-roam` on T2 relay — 2026-11-30

## Fixture and command

The disposable relay station `csta24` on `.39` joined one of two WPA3-SAE, PMF-required BSSIDs on root `.38` at 2417 MHz/20 MHz. It used an unpinned sole network, an isolated source address `198.18.88.2/30`, and a continuous 100 ms TCP connect stream to root `198.18.88.1:5201`. The production backhaul stayed on its separate 6 GHz radio. The root had independent per-BSSID authorization, MFP and SYN/SYN-ACK observers.

The exact integrated binary was invoked as `cameshd managed-roam -socket /tmp/ca-btm-go2/ctrl/csta24 -source A -target B -selection-log /tmp/ca-btm-go2/debug.raw -wait 15s` and again with A/B exchanged. It armed a private metadata-only monitor before the root sent a protected BTM request, verified the supplicant's fresh target selection and accepted response, and ran a guarded clean reconnect to that exact target. The command restored the original unpinned network setting and verified the target association before returning. The debug file lived only in the disposable root-owned 0700 station directory, was mode 0600, and was deleted after the test; retained evidence contains only allowlisted metadata.

## First integrated build

Build SHA-256 `2dcf5d6d98b751e100bd86ace3227c29a2e76c621460430fcedb079b73ff7226` completed B→A. The root independently verified target A authorized with MFP, and target TCP SYN/SYN-ACK pairs. Relay source-bound TCP had 440/450 successes; its only contiguous outage was sequences 117–126 (10 deadline misses), 1.100 s between the last and next successful attempts. Root's corresponding matched-response gap was 1.115500 s. A separately staged revised build SHA-256 `029dcbe2fe68b1bd2331bbb612ccd36f98dbd06bba261bae03f5779824056f8c` armed but **received no BTM** because the independent station watchdog had insufficient time remaining; it timed out without changing the station. [First-run receipts and stream](evidence/t2-btm-managed-go-2026-11-30/).

## Final combined build

The **same** final ARM64 binary SHA-256 `6f76bb0592337ed2eb6951835fd59c95f2e2e0e7f2a5aeeee235cc6131931351` then completed two requested directions in a fresh guarded fixture. Each invocation printed `armed private supplicant monitor` before invitation and `authorized target with unpinned network policy` afterward. The root observed PMF authorization and target-side client TCP in both directions.

| Requested handoff | Relay BSSID `COMPLETED` timeline | Relay source-bound TCP last good to next good | Root matched SYN-ACK gap |
| --- | --- | ---: | ---: |
| A → B | A through uptime 320645.20; B by 320645.80 | 1.300 s (12 consecutive 80 ms deadline misses) | 1.370194 s |
| B → A | B through uptime 320669.26; A by 320669.85 | 2.000 s (19 consecutive misses) | 1.510018 s |

The client remained on A for about nine seconds after the second request, then disconnected at uptime 320678.87 with reason 3 and no `locally_generated=1` flag in its supplicant event. It reconnected to B by 320679.87 **without another BTM request**. Root observed a driver station-deletion event on A while both APs remained up. The initiating component is unknown. Root's old-to-new matched-response gap for this unrequested move was 1.750464 s. The relay's strict TCP stream showed a 5.000 s contiguous outage (49 missed attempts) that began about four seconds **before** the A disconnect and ended after B reconnected. This means target A authorization and early packets did not establish sustained target service.

Across all 750 final source-bound TCP attempts, 637 succeeded and 113 missed the **80 ms connect deadline**. The three major contiguous miss runs were 12, 19, and 49 attempts; 33 other deadline misses occurred outside them. These are deadline misses, not a measured packet loss rate. Root's matched AP response gaps and relay's source-bound connect gaps answer different questions and are both retained. The final build therefore proves the bounded command can complete a protected move to either BSSID, but **does not qualify stable roaming performance or target retention**.

Safe final artifacts: [Go command receipts](evidence/t2-btm-managed-final-2026-11-30/go1.out), [reciprocal receipt](evidence/t2-btm-managed-final-2026-11-30/go2.out), [BTM decisions](evidence/t2-btm-managed-final-2026-11-30/btm.safe), [association events](evidence/t2-btm-managed-final-2026-11-30/events.safe), [750 source-bound attempts](evidence/t2-btm-managed-final-2026-11-30/traffic.csv), [first BSSID timeline](evidence/t2-btm-managed-final-2026-11-30/timeline.csv), [second BSSID timeline](evidence/t2-btm-managed-final-2026-11-30/timeline2.csv). The root companion is `docs/validation/t2-managed-btm-root-2026-11-30.md` in commit `681f67b` on `experiment/t2-native4-root`.

## Restoration and remaining gate

The relay watchdog restored ath0 to channel 11 / 2462 MHz / 20 MHz. `csta24`, its private address and route, temporary credential, debug/config files, controls and guards were removed. Boot ID remained `ca6c9a17-1b59-4e82-9844-dee69d2c5a70`; `/etc/config/wireless` SHA-256 remained `23349427fff3536227ff4e4836fab23770efcd35d0fb786c42a1a4e313e4ae56`; the production route to `10.98.98.1` still used `wmbhsta0`. Root independently verified its own restoration.

The next gate is to diagnose why target A's data path degraded and its station was deleted after the second handoff, then run enough paired client-bearing roams to measure a distribution. This was two BSSIDs on one root radio and one managed T2 client; consumer-client and physical cross-node roaming remain unmeasured.

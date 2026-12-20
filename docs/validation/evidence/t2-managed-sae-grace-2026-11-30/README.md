# T2 managed SAE grace regression, 2026-11-30

Three **separate, single-direction** A→B trials used a disposable WPA3-SAE,
PMF-required station `csta24` on relay `.39` and two protected BSSIDs on one
root `.38` radio at 2417 MHz/20 MHz. A was `06:03:7f:12:15:15`, B was
`0a:03:7f:12:15:15`. The private client address `198.18.88.2/30` routed only
through `csta24` to root `198.18.88.1:5201`; independent Ethernet SSH and the
6 GHz backhaul remained available. Each trial had 30/30 pre-invitation TCP
connects, an armed private supplicant DEBUG monitor, one target-specific BTM,
and a 300-attempt source-bound TCP stream at 100 ms pacing with an 80 ms
connect deadline. Per-device rollback guards covered the APs, station and
temporary channel alignment. The station profile had one SAE-only network,
required PMF and no BSSID pin.

| Binary behavior | ARM64 SHA-256 | TCP connects | Longest missed run | Last good to next good | Accepted BTM response to station disconnect |
| --- | --- | ---: | ---: | ---: | ---: |
| Flat 900 ms native grace, DEBUG polling capped at 100 ms | `5a753e2c91538ca9043252181e201dfd3c43bf553c581baa7d54343915200128` | 273/300 | 26 | 2.699945 s | 1.499 s |
| Status-aware grace, including SAE handoff states | `bcbfb61ef2a3f5f0d4f8da341a62576495b317d892f7402e3a321b38a315b4a3` | 275/300 | 25 | 2.600540 s | 1.531 s |
| **Final: immediate SAE fallback; FT-SAE grace retained** | `40e74d2b4beb03b5e7f5896e1f4bef5cbae707534213249b98d6329642db8a0c` | **283/300** | **17** | **1.799853 s** | **0.611 s** |

Every command returned `authorized target with unpinned network policy`.
Relay final readback in each trial was B, SAE, `pmf=2`, `COMPLETED`; the
network BSSID readback remained `FAIL` (unset). Root independently verified
source authorization with MFP before BTM, target authorization with MFP,
and paired target TCP SYN/SYN-ACK traffic. For the first two trials, its
matched TCP gaps were 2.684960 and 2.632178 seconds with zero capture drops
(root companion commit `ec191dd9`). In the final trial, root reported target
authorization 0.93 seconds after invitation and an independent 1.794352-second
matched TCP gap with zero capture drops (root companion commit `c5edf767`).
The station probe scheduler's
maximum start lateness was 7.364, 7.423 and 1.085 ms respectively; these
misses were deadline failures, not packet-loss measurements.

The final immediate-SAE behavior removed about 0.9 seconds from the observed
response-to-disconnect and strict service gaps versus the flat-grace trial.
One run per candidate on separately recreated physical fixtures is too small
to qualify a latency distribution or attribute the entire difference to the
code. The final 1.8-second strict service gap still does **not** meet a
subsecond client-roaming objective; it also remains slower than an earlier
physical A→B baseline of about 1.3 seconds under a related fixture. These
were two BSSIDs on one root radio
and a managed T2 station, not cross-node or consumer-client roaming.

`grace900.tgz`, `progress.tgz` and `ftonly.tgz` retain the allowlisted
station-side CLI receipts, source-bound per-attempt CSV, authorization/policy
readbacks and event timestamps. Private supplicant DEBUG logs and the SAE key
were not retained. The first setup attempt expired before command arm: the
command refused with `source secured association not confirmed`, no BTM was
sent, and the fixture was cleaned before these three scored trials.

After the final trial, `csta24` and private files were removed, the local CSA
watchdog restored `ath0` to stock 2462 MHz/20 MHz, the 6 GHz management route
remained on `wmbhsta0`, boot ID remained
`ca6c9a17-1b59-4e82-9844-dee69d2c5a70`, and `/etc/config/wireless`
SHA-256 remained
`23349427fff3536227ff4e4836fab23770efcd35d0fb786c42a1a4e313e4ae56`.

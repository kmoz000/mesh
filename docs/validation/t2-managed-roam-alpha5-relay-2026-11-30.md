# Alpha.5 managed roam repro and guarded fix on T2 relay — 2026-11-30

## Setup

Two disposable WPA3-SAE, PMF-required BSSIDs on root T2 `.38` shared an isolated bridge at 2417 MHz/20 MHz. Relay T2 `.39` used disposable `csta24` with one **unpinned** supplicant network and source address `198.18.88.2/30`; its production 6 GHz backhaul remained on `wmbhsta0`. Each 802.11v invitation named exactly one allowlisted peer BSSID. Every test kept a continuous 100 ms source-bound TCP connect stream to root `198.18.88.1:5201` with an 80 ms deadline, a 100 ms BSSID/state timeline, and a 1 s `iw dev csta24 link` counter sample. Root independently recorded AP authorization/MFP and matched SYN/SYN-ACK pairs.

The published `v0.2.0-alpha.5` ARM64 archive SHA-256 was `e5b611486a19c9de8b8522b45b19052b68c43ea521ea887918be1557b9ab258f`; its extracted `cameshd` SHA-256 was `9ecb9e41c4730d2d803de84ccf311f7fb929376e10685371cfca9480bff16c84`. The later **candidate fix**, tested separately, had binary SHA-256 `870148491751836e3e1fd1bb08bfc7d9d015df53350d97d9f16f2bfca74dbd05` (source commit `9e4b3cc`). The latter is not the published alpha.5 binary.

## Published alpha.5 failure

On one A→B request, the relay supplicant selected B and sent BTM response `status=0`. The published `managed-roam` command printed `disconnect refused` followed by `station profile changed during handoff`; B had **no SAE authentication, M1, MFP authorization, or TCP** on root. The client recovered on A. The relay 1100-attempt stream had 1068 successes; the failed BTM caused 16 consecutive deadline misses, bracketed by successful connects 1.700 s apart. A second 16-miss gap was a separately authorized, direct isolated-station control diagnostic: after A was stable for over 37 seconds, `wpa_cli DISCONNECT` returned `OK`, status became `DISCONNECTED`, `RECONNECT` returned `OK`, and A reached SAE `COMPLETED` again. This confirms the QSDK command works when the client is stable; the alpha.5 failure occurred during the in-flight BTM handoff. A delayed untagged control reply is a plausible cause, **not proven from this device trace alone**.

The initial `iw dev csta24 station dump` returned no peer rows even while associated on this QSDK build. The later `iw dev csta24 link` path exposed BSSID, RX/TX bytes and packets, signal, and PHY-rate text, sampled with boot ID and monotonic uptime. The driver-reported bitrate values are retained as raw telemetry, not treated as measured throughput.

[Alpha.5 command output](evidence/t2-alpha5-roam-2026-11-30/go1.out) · [BTM/association events](evidence/t2-alpha5-roam-2026-11-30/events.safe) · [TCP attempts](evidence/t2-alpha5-roam-2026-11-30/traffic.csv) · [BSSID timeline](evidence/t2-alpha5-roam-2026-11-30/timeline.csv) · [empty station-dump samples](evidence/t2-alpha5-roam-2026-11-30/rf.csv) · [working `iw link` samples](evidence/t2-alpha5-roam-2026-11-30/link.csv).

## Candidate fix: three protected moves and unpinned holds

The separate candidate fixed the control-request timeout handling and used a fresh private socket for subsequent commands. It passed local delayed-ACK regressions before this hardware run. With the same pair and *one identical candidate binary* on the relay, three BTM requests completed. Each requested target reached SAE `COMPLETED`, was independently authorized/MFP on root, and carried client TCP. The command restored the original unpinned policy after each move.

| Requested move | Root source departure → target authorization | Root matched TCP reply gap | Relay strict TCP last good → next good | Unpinned target hold before next request/end |
| --- | ---: | ---: | ---: | ---: |
| A → B | 312734.78 → 312735.50 (0.72 s) | 1.211990 s | 1.199 s; 11 consecutive misses | B remained authorized 26.10 s before next request |
| B → A | 312761.68 → 312762.89 (1.21 s) | 1.763164 s | 1.701 s; 16 consecutive misses | A remained authorized 40.17 s before next request |
| A → B | 312803.14 → 312804.34 (1.20 s) | 1.759782 s | 1.801 s; 17 consecutive misses | B was still authorized/MFP at 312868.86, **64.52 s** after authorization |

The relay 1450-attempt source-bound TCP stream had **1386 successes** and **64 misses of its 80 ms connect deadline**. Beyond the three main handoff runs, there were 20 other deadline misses. Those are not a measured packet-loss rate. The 1 s `iw link` samples show the selected BSSID, signal and counters across all three moves; `iw station dump` cannot supply per-peer retry/failure fields on this firmware. Root recorded 1367 matched client TCP reply pairs and 195 QSDK station-table samples, with no simultaneous source/target station record. The companion root report is `docs/validation/t2-managed-btm-hold-2026-11-30.md` at commit `a68279f` on `experiment/t2-native4-root`.

No unrequested return was observed during the 26.10, 40.17, and 64.52 second unpinned holds. The prior unrequested A→B return was **not reproduced**; this run does not establish that the candidate fixed it or that the QSDK 30 s initial inactivity setting caused it. A fourth planned request was skipped when its exact scheduler window elapsed before a monitor could safely be armed, so it adds no outcome.

[Candidate command receipts](evidence/t2-alpha5-fixed-roam-2026-11-30/go1.out) · [second receipt](evidence/t2-alpha5-fixed-roam-2026-11-30/go2.out) · [third receipt](evidence/t2-alpha5-fixed-roam-2026-11-30/go3.out) · [BTM/association events](evidence/t2-alpha5-fixed-roam-2026-11-30/events.safe) · [1450 TCP attempts](evidence/t2-alpha5-fixed-roam-2026-11-30/traffic.csv) · [BSSID timeline](evidence/t2-alpha5-fixed-roam-2026-11-30/timeline.csv) · [1 s RF/link counters](evidence/t2-alpha5-fixed-roam-2026-11-30/link.csv).

## Restoration and scope

Both relay campaigns used independent router-local CSA and station watchdogs. The final relay state read back ath0 on original channel 11 / 2462 MHz / 20 MHz, `csta24` absent, no private `198.18.88.0/30` route, the source-bound production route to `10.98.98.1` via `wmbhsta0`, unchanged boot ID `ca6c9a17-1b59-4e82-9844-dee69d2c5a70`, and unchanged `/etc/config/wireless` SHA-256 `23349427fff3536227ff4e4836fab23770efcd35d0fb786c42a1a4e313e4ae56`. Private credentials, debug/config files, binaries and guards were removed. Root independently verified its own baseline.

This is one managed T2 station between two BSSIDs on one root radio, with three successful candidate handoffs and finite holds. It does not qualify arbitrary consumer clients, physical cross-node roaming, loaded percentiles, or a stable release claim for the **published** alpha.5 build that failed this test.

## Published alpha.6 ARM64 runtime

The signed CI archive SHA-256 is `cb8d2ba0b71efd1ca5f34c5d8a4f453430b10e1b2c4c34eb2c790d054614e4b1`. On each T2 the unpacked binary matched `b72ec518a79c5e480de5340fe4d83afbec86245756df300b4bc851ad188d2843` and passed `cameshd selftest`. It sampled nine two-second RF observations on the existing 6 GHz backhaul in each direction. Each endpoint produced two scored V2 windows with the frozen synthetic bundle and received 17/17 simultaneous source-bound ICMP replies. The release binaries ran from tmpfs and the installed services kept running. The three protected handoff measurements above used the build of the fix identified earlier in this report. [Root self-test and RF trace](evidence/t2-alpha6-release/root.txt.gz) · [Relay self-test and RF trace](evidence/t2-alpha6-release/relay.txt.gz)

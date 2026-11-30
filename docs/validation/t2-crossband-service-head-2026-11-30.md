# A congestion model fitted on the 6 GHz backhaul warned continuously on a 5 GHz client

The fixed congestion head returned class 1 on **all 65 scored observations** from a physical T2 client at 5745 MHz/80 MHz. It warned before both controlled outages and during **48 of 48 healthy forecast windows**. An always-warn baseline produced the same decisions. Both the original RF model and the traffic-present baseline stayed healthy throughout every eligible window. [Replay results](evidence/t2-crossband-service-head/score.json)

The 5 GHz trace came from a separate service and radio profile on the same two T2s and predates model fitting. This retrospective test replays the original device-observed inputs through the production integer scorer. The 1,302-byte congestion bundle, class threshold, lead horizon and traffic baseline all come from the earlier 6 GHz study. The model previously warned before two of three congestion events on a prospective same-link holdout, with 18 false warnings in 71 eligible healthy windows. The 5 GHz trace contributed no training data or parameter selection. [Model and original holdout](t2-congestion-transfer-2026-11-30.md)

The WPA3 client sent a fresh source-bound TCP request every 100 ms through its station interface to an echo server on the relay. Its own kernel clock timestamps both RF and service probes. Of 1,900 attempts, 1,824 preceded the independently determined listener cutoff. There were 257 failed echoes and five successful echoes taking over 10 ms. The two deliberate AP removals produced 128 and 129 consecutive misses. Service recovered after each. [Client topology and capture](t2-ai5-controlled-root-2026-11-30.md) · [Listener timing](evidence/t2-ai5-controlled-root-2026-11-30/censor.json)

| Frozen decision rule | Warnings in 8 positive windows | Warnings in 48 negative windows | Distinct outages warned |
|---|---:|---:|---:|
| 6 GHz congestion head | 8 | 48 | 2/2 |
| Original RF model | 0 | 0 | 0/2 |
| Traffic-present baseline | 0 | 0 | 0/2 |
| Always healthy | 0 | 0 | 0/2 |
| Always warn | 8 | 48 | 2/2 |

The table applies separately to each prespecified outcome. For the rolling outcome, three slow or failed echoes in ten announced each onset. The head first warned 8.87 and 8.61 seconds before those onsets within the eligible horizon. For abrupt outage, the first of three consecutive failed echoes marked onset, giving 8.59 and 8.33 seconds. These are two labels on the same two physical events. The eight positive and 48 negative windows overlap in time. Nine scored windows were censored and 21 additional RF rows were cold-start observations. Ten sampling attempts returned no peer telemetry. [Source segments and independent echo data](evidence/t2-ai5-controlled-root-2026-11-30/raw)

Only eight of 56 eligible warnings were followed by either prespecified outcome within its forecast horizon. This operating point provided no discrimination between upcoming service loss and healthy service. The induced AP removals establish no natural fade, jamming or attack performance. This evaluation ran offline and changed no router settings.

Reproduce from the repository root with Python 3.10+ and Go.

```sh
d=docs/validation/evidence/t2-crossband-service-head
python3 "$d/score.py" | diff - "$d/score.json"
```

## Profile enforcement on both T2 routers

The fixed live caller ran on both T2s using the identical 6 GHz AP profile, frozen congestion bundle and temporary ARM64 binary from revision `8fce6c4` (binary SHA-256 `6ec3160af46c9b3d8b4720fb8d547a5805ef15f042b058a67c6a0b9f25d767c2`). Each device verified all three file hashes before sampling its existing backhaul. On the root AP the first poll had incomplete counters, seven matching polls warmed the profile and the last four returned class 0. On the station the profile mismatched on all twelve polls. Each mismatch omitted both class and logits. The model files and foreground binaries were removed on both routers after capture. This verifies that applicability checks work on the actual driver. Service outcomes were not labelled in this capture. [Root AP](evidence/t2-crossband-service-head/scope-38.jsonl.gz) · [Relay station](evidence/t2-crossband-service-head/scope-39.jsonl.gz)

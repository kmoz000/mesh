# Frozen predictor on archived T2 field outcomes

**Keep the learned predictor in shadow mode.** Three time-separated sessions on one T2 pair were recorded after the model was frozen. The model issued zero outage warnings in 102 future-covered endpoint windows, all backed by successful traffic. It proposed degradation in 29 of those windows. The archives supplied **zero independently labelled natural positive incidents** on which this model could be qualified. In a separate forced-disconnect challenge it warned before **0 of 2** independently observed relay-direction outages.

The tested artifact was the 27→16→8→3 fixed-point network trained on synthetic observations, committed at 20:54:26 UTC on 29 November. Its bundle SHA-256 is `7c39c50f96254c9d0a80261172634cf07d15a0158dcfb5ee06aa19c8b876eff4`. Its payload hash is `5431a4f5d13947360ce5b4618f6fdd0913119cfa703486d782a7e3e97253266e`. The audit reused production integer inference, the existing feature schema and the existing warning threshold of two consecutive class-2 predictions with a 30-second cooldown. Class 1 means a current degradation proposal. A healthy traffic outcome alone cannot establish that a class-1 RF observation was incorrect. [Frozen bundle and training results](v2-trained-synthetic-2026-11-29.md)

## Time holdout after the freeze

Each physical session sampled both directions of the same link. Each endpoint sent 600 independently bound 100 ms ICMP probes and received all 600. Boot, interface, peer, route, cadence and published input digests were verified. The host rescored each eligible on-device Q8.8 vector and reproduced every recorded class. The resulting 17 windows per direction had a full 12 seconds of future traffic coverage, allowing the predeclared 2–10 second warning horizon and censoring margin. Earlier live summaries counted 18 ready windows using contemporaneous coverage.

| Session start UTC | Root model, healthy / degrading / failing | Relay model, healthy / degrading / failing | Recorded deterministic severity, root / relay |
| --- | --- | --- | --- |
| 21:20:13 | 17 / 0 / 0 | 4 / 13 / 0 | Teacher not captured |
| 21:24:47 | 17 / 0 / 0 | 14 / 3 / 0 | Original teacher, 17 failing / 17 healthy |
| 21:27:35 | 17 / 0 / 0 | 4 / 13 / 0 | Corrected teacher, 17 healthy / 17 healthy |

The acquisition times are later than the frozen model commit. All three sessions used the same routers and site, and the team had already reviewed earlier outcomes before the last session. The three negative episodes produced six correlated endpoint traces. Independent validation on a previously unseen device or site remains open. Each endpoint contributed 32 seconds between its first and last eligible prediction in each session. Zero class-2 warnings over 192 endpoint-seconds gives little precision for operational false alarms per day. Natural event recall, warning lead time and calibration remain unmeasured. [Underlying live-run receipts](evidence/v2-trained/teacher-pair.json)

## Injected challenge

Four pre-freeze campaigns had relay-local RF histories, same-boot independent probes, and root fault and association-down markers. Across the campaigns there were 20 externally forced deauthentications. The label required at least three consecutive unanswered **scheduled** relay requests followed by recovery under that probe's reply deadline. Individual local send errors are distinguished from transmitted packet losses in the source auditor. The root's opposite-direction recovery probes use a different outcome definition.

| Campaign | Forced commands | Qualifying relay outages | Fully scored, labelled windows | Class 0 / 1 / 2 |
| --- | ---: | ---: | ---: | --- |
| live2927 | 1 | 0 | 26 | 14 / 12 / 0 |
| live2928 | 7 | 0 | 241 | 126 / 115 / 0 |
| live2929 | 2 | 0 | 34 | 21 / 13 / 0 |
| c22nov29b | 10 | 2 | 213 | 142 / 71 / 0 |

Both qualifying onsets belonged to the last campaign, trials 2 and 4. Across the eight eligible positive precursor rows, the model returned five healthy and three degrading classifications. It emitted no outage alert. The archived daemon's anomaly/degrading flags were also clear before both onsets. With zero early detections, lead time has no value. The two outages came from one manipulated link, with no evidence of an RF precursor before the intervention. They were never included in natural recall or training. [Original fault/probe alignment](t2-deauth-field-ai-provenance-2026-11-29.md)

## Additional retrospective evidence

| Independent traffic cohort | Frozen model result | Qualification |
| --- | --- | --- |
| One-hour idle relay on Nov 29 | 1,219 healthy, 574 degrading, 0 failing in 1,793 eligible windows | 36,000/36,000 source-bound replies. Recorded deterministic flags were clear. One earlier-seen interval. |
| One-minute relay capture on Nov 29 | 12 healthy, 7 degrading, 0 failing in 19 eligible windows | 600/600 replies with zero observed deterministic flags. Earlier-seen interval. |
| Nov 26 baseline on the relay's earlier peer | 749 healthy, 144 degrading, 0 failing in 893 future-covered windows | 18,120/18,120 replies. Native station reads and their availability flags were replayed. Historical traffic timestamps join by UTC with recorded route evidence, but the probe lacks a boot identity. |
| Traffic-only A/B/A on Nov 29, root endpoint | 79 healthy, 0 degrading, 0 failing | Downsampled 660 `iw` snapshots to a two-second grid using actual elapsed time. Required healthy boot-bound radio and overlay coverage and matching predictions under 32- and 64-bit byte counters. Excluded 63 otherwise covered samples with incomplete windows or ambiguous width. The relay trace lacked inactivity, a required feature with no missingness indicator. |

The A/B/A sampling period and its independent probes already appeared in earlier reports. The new offline replay produced 79 width-independent root predictions. The campaign recorded no live teacher flags. The quiet-class counts combine to no new independent positive events. The one-hour and one-minute strict retrospective sessions, the three post-freeze quiet sessions, the traffic-only A/B/A, and the legacy UTC-only session are **seven distinct negative time episodes** observed at one site with differing provenance. The four injected campaigns are kept separate even when their relay probes saw no qualifying outage.

## Archive coverage and reproduction

The offline search covered the shared project checkout, 121 registered worktrees including ignored build artifacts, and host temporary captures. The initial inventory contained 359 JSONL working copies with 49 distinct payload hashes. The search also examined probe JSON and compressed manifests, one complete traffic campaign and two incomplete startup or diagnostic directories, dual-ended `iw` captures, historical RF manifests, deauthentication markers, TCP receipts and the new 6595 MHz passive-scan probes. Copies, prefixes, partial runs and replays of the same record did not create new episodes. Remaining packet-loss, roaming, queue-limit, wired and topology experiments did not supply an attributable full prediction window together with independently aligned future outcomes for this frozen model. Controller topology-only captures lack local station RF. Survey/duration availability was preserved, and absent inactivity was never synthesized. [Inventory by content hash](evidence/t2-frozen-field-audit/inventory.csv) · [Machine-readable cohort results](evidence/t2-frozen-field-audit/report.json)

Build both scorers and run the audit with the original local artifacts. `INTEGRATION` is the checkout that contains the ignored deauthentication, field and trained-model captures. `WORKSPACE` contains the November 26 raw baseline directory. Missing inputs fail the audit.

```sh
go build -o /tmp/t2-v2-replay ./tools/predict-v2-replay
go build -o /tmp/t2-field-score ./tools/field-v2-score
python3 tools/field-ai-capture/audit_frozen_field.py \
  --integration "$INTEGRATION" --workspace "$WORKSPACE" \
  --replay /tmp/t2-v2-replay --scorer /tmp/t2-field-score \
  --temp /tmp/t2-field-replay-output
```

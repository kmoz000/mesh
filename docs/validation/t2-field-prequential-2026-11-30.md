# T2 field prediction: causal replay and service gate (2026-11-30)

The frozen V2 bundle is a synthetic-trained shadow model. Its current-rule student learns a bounded RAM-only residual from recorded deterministic rule classes. The row-level replay added here scores the frozen model, the student **before** the current teacher update, the previous-teacher baseline, and the always-healthy baseline. It verifies the captured integer logits, bundle/schema/peer/boot/sequence/cadence before any row can enter an evaluation. Neither an independent service outcome nor a model prediction trains the student.

`docs/validation/evidence/t2-field-prequential-2026-11-30/teacher-replay.json` replays all six archived native `predict-sample` streams against the frozen bundle. The corrected teacher pair has 36 scored rows, all rule-healthy. On root, frozen and preupdate student have 0/18 teacher disagreement. On relay, frozen has 14/18 disagreement and the preupdate student 2/18; always healthy has 0/18. Those are **teacher agreement** numbers, not outage prediction. The earlier original-teacher root stream classified 18/18 working-link windows failing because driver inactivity was misread; it is retained as a regression and cannot be a positive field label. Two streams have no teacher and cannot train the student. The streams are repeated observations of the same T2 pair.

The separate [frozen field audit](evidence/t2-frozen-field-audit/report.json) covers the legitimate earlier RF and source-bound probe evidence: the one-hour negative session had 1,793 labelled windows and 36,000/36,000 received probes; the brief negative session had 19 windows and 600/600 probes; three post-freeze paired sessions had 102 future-covered endpoint windows and no natural outage. Earlier injected deauth commands yielded only two qualifying service outages, with 0/2 frozen-model warning hits. The older November 26 probe lacks a boot ID, so its UTC-only join cannot meet this gate. Repeated windows, duplicated captures, and paired endpoints are not independent incidents. **Natural field onset recall remains unmeasured.**

## Exact service-outcome replay

For a new capture, run one evaluation per uninterrupted native trace segment:

```sh
python3 tools/field-service-eval/evaluate.py \
  --trace predict-001.jsonl --service service.jsonl \
  --model docs/validation/evidence/v2-trained/synthetic.bundle \
  --source 198.18.88.5 --destination 198.18.88.4:5202 \
  --service-interface cawlan5 \
  --role holdout --provenance controlled --output evaluation-001.json
```

The service file has consecutive 100 ms scheduled, source-bound, same-boot TCP echo attempts with `seq`, `kernel_boot_id`, `interface`, `source`, `destination`, `uptime_ms`, `uptime_error_ms`, `scheduler_late_ms`, `deadline_ms`, and `echo_ok`. A service onset is the **first** of at least three consecutive qualified failed attempts. A positive RF row is 2–10 s before that onset. A negative RF row requires a complete, zero-loss 12 s future. All other rows are censored. Scheduler lateness over 20 ms, clock uncertainty over 10 ms, service gaps over 210 ms, no peer, and RF warmup do not establish a positive or negative. A missing radio row during an outage is not a model miss or hit. The report stores raw SHA-256 bindings, mask histogram, missing counter count, per-window alarm counts, distinct onset hits, and always-healthy baseline.

Warnings are severity 1 or 2. The false-warning rate denominator is eligible RF observation time at the 2 s scoring cadence, so overlapping 12 s futures are not treated as independent hours. A controlled power/association trial remains marked `controlled`; it does not estimate natural jamming, attack, or roaming recall. Same-site temporal holdout is weaker than a different-router or different-environment holdout. No shadow score here authorizes radio or forwarding action.

The probe's owned client interface (`cawlan5`) is separate from the radio station interface (`csta5`) in the new 5 GHz topology. The operator must bind those identities to the recorded topology; a matching kernel boot alone does not establish that the source-bound service path crossed the scored radio.

When the independent echo listener has a fixed shutdown guard, pass its verified same-boot root uptime with `--service-stop-uptime-ms`. The tool preserves the full raw service SHA, excludes attempts at or after teardown from labels, and censors any future window crossing that boundary. The cutoff and excluded count are in the report.

## Controlled 5 GHz holdout

The final [controlled summary](evidence/t2-field-prequential-2026-11-30/controlled-summary.json) is bound to the source-bound client evidence commit `d64c057`. The client `cawlan5@if227` is a macvlan child of station `csta5` (ifindex 227), and the `.5` namespace route to `.4:5202` uses that interface. The raw 1900-attempt TCP echo trace and all native RF segments are preserved. A conservative root-uptime cutoff of **319734280 ms** excludes 76 final attempts near the echo listener's timed teardown; the raw tail remains in the SHA-bound file. The two earlier outage runs each had a recent good echo, then 128 and 129 consecutive failed 100 ms attempts, then recovered. They were caused by controlled removal of the private 5 GHz AP, not a natural fade or jammer. Power-limit commands earlier had no measured readback or RSSI effect and do not supply fade labels.

Across the three nonempty client-radio sessions there were 86 RF rows: 21 warmup, 65 scored. Ten other session attempts produced **zero** RF rows because the exact peer was unavailable. Of scored rows, eight were 2–10 s precursors to the two controlled onsets with uninterrupted successful service before onset; 48 had complete zero-loss 12 s futures; nine were censored. The frozen model, preupdate student, previous-teacher baseline, and always-healthy baseline each warned on **0/2** observable controlled onsets and on **0/48** eligible negative windows. The three frozen/student class-1 warnings in the final short segment occurred **after** the fixture cutoff, while the echo listener had expired. They are labelled `censored_fixture_teardown`: neither verified radio false alarms nor successful precursors. All 65 scored rows had presence mask 995: both rate and all five counter pairs were present, while both duration channels and survey were absent. There were no missing rule-counter rows.

This controlled experiment shows that the shadow model did **not** anticipate either abrupt service outage in this one site and configuration. It supplies no natural outage recall, fade recall, attack attribution, or deployment gate. A model action or online training update must not be inferred from these results.

A separate committed 2.4 GHz air-client campaign has 60 native RF rows, 53 scored, all frozen/student/rule healthy with zero teacher disagreements. Its 294 service deadline misses were induced by Ethernet-underlay experiments, so they are not radio-link positive labels and are excluded from RF onset recall. The archived source and raw SHA appear in `teacher-replay.json`. This adds a distinct radio configuration for negative/teacher-coverage context, not an independent environmental holdout.

## Association readback and service recovery

Reanalysis of the archived 5 GHz trial measured when station readback detected each outage and when forecasting resumed. Across 1,824 pre-teardown echo attempts, the independent client lost service twice, for 128 and 129 consecutive attempts. In the 2–10 seconds before each onset, four eligible RF forecasts were available. The frozen model, the contemporaneous deterministic rules and the always-healthy baseline each gave zero warnings. These were abrupt, controlled AP removals on the same hardware. They supply two challenge events and no natural fade or attack labels.

The station produced two distinct disconnected-state runs. Both first appeared **after** the first failed echo. Bracketing each readback between consecutive kernel-uptime timestamps places detection 0.75–1.80 seconds after the first onset and 0.51–1.56 seconds after the second. This is observed incident detection at the receiver. The independent echo recovered before the forecast model finished rebuilding its history. The next valid score arrived 13.97 seconds after the first recovery. The service listener's conservative cutoff preceded the next valid score after the second recovery. [Machine-readable episode measurements and input hashes](evidence/t2-field-prequential-2026-11-30/association-visibility.json)

Reproduce the measurement from the repository root.

```sh
python3 tools/field-service-eval/association_visibility.py docs/validation/evidence/t2-ai5-controlled-root-2026-11-30
```

The production `predict-feedback` auditor now accepts indexed `predict-sample -continue-on-missing` traces. It counts explicit telemetry gaps separately, checks the new RF sequence from one, and requires eight contiguous observations after each gap before accepting another forecast. Acquisition identity, independent probe verification and frozen-logit checks apply across the capture.

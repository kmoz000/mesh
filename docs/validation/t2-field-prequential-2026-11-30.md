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

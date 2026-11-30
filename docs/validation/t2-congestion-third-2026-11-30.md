# A demand-trend forecaster on the third physical T2 congestion capture

A seven-feature logistic classifier warned before **two of three measured service-latency episodes**, with **9.11 s and 8.63 s** lead. It falsely warned on **11 of 63 eligible quiet windows (17.5%)**. The load-only comparator, tuned on the same development data, missed all three and falsely warned on 12 windows. This met the prespecified same-pair comparison. An operator would still receive frequent unnecessary warnings. The learned classifier was evaluated by causal replay of the recorded hardware RF samples. The previous head ran on the router during acquisition. [Frozen test plan](evidence/t2-congestion-third-2026-11-30/plan.md) · [Scores and denominators](evidence/t2-congestion-third-2026-11-30/result.json)

| Frozen method | Episodes warned / observed | Positive windows warned / eligible | Quiet windows warned / eligible |
|---|---:|---:|---:|
| Logistic classifier | 2/3 | 4/12 | 11/63 |
| Tuned threshold on current byte rate | 0/3 | 0/12 | 12/63 |
| Any measurable traffic | 2/3 | 8/12 | 13/63 |
| Earlier congestion head | 2/3 | 8/12 | 15/63 |
| Always healthy | 0/3 | 0/12 | 0/63 |

The classifier warned before the upload ramp and the reverse-direction ramp. It missed the abrupt unpaced upload from idle. The any-traffic baseline and the earlier head warned before the same episodes with the same lead times. The new classifier's gain over these alternatives was fewer false warnings. The quiet windows overlap. They represent opportunities to issue a warning on one device, with limited evidence about other sites.

Training used the previous two T2 captures, including the earlier head's former holdout. Both are development data for this experiment. The new fit used 24 positive and 111 quiet windows. Inputs were current and previous link demand, its last two changes, current TX and RX PHY rates and the TX retry fraction. The fitting script used class-balanced, L2-regularized logistic regression and selected both decision thresholds on development data using balanced accuracy. Commit `f36de75` froze the model, thresholds, evaluation code and traffic plan before acquisition of the third session. [Frozen parameters and training digests](evidence/t2-congestion-third-2026-11-30/frozen.json) · [Fit and score implementation](../../tools/field-service-eval/causal_demand.py)

### Independent service and radio measurements

The T2 root and relay retained their existing 6595 MHz, 160 MHz association. Across 220 seconds, the client attempted 2,200 independent 1 KiB TCP echoes with an 80 ms deadline and 2,120 succeeded. All three congestion onsets met the three-of-ten rolling condition with three **successful** echoes exceeding 10 ms. Their triggering RTTs in milliseconds were (15.6, 11.5, 10.6), (15.3, 20.6, 31.4) and (22.5, 28.9, 41.1). Eighty attempts timed out during the run. The separate three-consecutive-failure outcome recorded three onsets. The load schedule and service measurements did not enter inference. This session gives no labels for natural RF failure, interference source or jamming. [Raw service observations](evidence/t2-congestion-third-2026-11-30/service.jsonl.gz) · [Independent rolling outcome analysis](evidence/t2-congestion-third-2026-11-30/oracle.json.gz)

The release sampler captured 111 RF rows, seven of which warmed its history. Of the remaining 104, the service evaluator labeled 12 positive, 63 negative and 29 censored using the existing 2–10 s warning horizon and 12 s healthy lookahead. All 15 individual iperf receiver processes returned traffic under the stock queue and radio settings. [RF trace](evidence/t2-congestion-third-2026-11-30/rf.jsonl.gz) · [Load receipts](evidence/t2-congestion-third-2026-11-30/traffic.json) · [Timed interventions](evidence/t2-congestion-third-2026-11-30/markers.gz)

An initial setup attempt had no working inbound allowance for the relay's private service ports and all load connections were refused. It was excluded before label inspection. After the relay owner installed the scoped allowance and rearmed its timer, the root verified three exact echo replies and an independent receiver transfer before starting the unchanged frozen protocol. Temporary services and their scoped allowance were removed after the completed capture. [Invalid setup receipt](evidence/t2-congestion-third-2026-11-30/invalid-transport.json) · [Root cleanup](evidence/t2-congestion-third-2026-11-30/root-restored) · [Relay evidence, commit 6a27c5c8](evidence/t2-congestion-holdout-relay-2026-11-30/)

### Reproduce

Run from the repository root. The first command reconstructs the preregistered model solely from development data. The follow-up commands score the third session without refitting.

```sh
a=docs/validation/evidence/t2-backhaul6-ai-congestion-root-2026-11-30
b=docs/validation/evidence/t2-congestion-transfer-2026-11-30
c=docs/validation/evidence/t2-congestion-third-2026-11-30

python3 tools/field-service-eval/causal_demand.py fit \
  --pair "$a/raw/rf.jsonl" "$a/congestion-score.json.gz" \
  --pair "$b/rf.jsonl.gz" "$b/holdout-score.json.gz" | diff - "$c/frozen.json"

python3 tools/field-service-eval/evaluate.py \
  --trace "$c/rf.jsonl.gz" --service "$c/service.jsonl.gz" --model "$b/congestion.bundle" \
  --source 10.98.98.1 --destination 10.98.98.2:5206 --service-interface br-lan \
  --role holdout --provenance controlled --outcome congestion --output /tmp/t2-third-score.json

python3 tools/field-service-eval/causal_demand.py score \
  --pair "$c/rf.jsonl.gz" /tmp/t2-third-score.json --model "$c/frozen.json" | diff - "$c/result.json"
```

### On-device shadow advisory

The Linux sampler can emit the frozen model's decision alongside the ordinary RF sample. The flag is opt-in. Its only output is a JSON field. The classifier receives the current RF features and two earlier demand measurements. It has no access to the echo outcomes or intervention schedule.

```sh
cameshd predict-sample -interface wmbh0 -peer 00:03:7f:12:1b:1b -service-demand -samples 8
```

On the AP role, the sampler requires measured TX and RX PHY rates plus packet, retry and bidirectional byte counters. It waits for a complete RF window and two contiguous demand observations at the two-second cadence. A peer, association, channel or interface generation change resets the demand history. Other APs supplying the required counters can emit `unvalidated_shadow`, including those with a different interface name or peer MAC. The exact measured link and feature profile emits `measured_profile`. Each advisory carries the model digest, decision score, warning threshold and decision. Unavailable scores omit the field.

The device replay compared the logits and decisions to a CSV generated by the original frozen Python forecaster, including every eligible row irrespective of later service labels. Recreate the reference and run the Go parity test on Linux from the repository root.

```sh
d=docs/validation/evidence/t2-congestion-third-2026-11-30
python3 tools/field-service-eval/demand_parity.py "$d/frozen.json" "$d/rf.jsonl.gz" | diff - cmd/wmeshd/testdata/demand_v1_holdout.csv
go test ./cmd/wmeshd -run '^TestServiceDemand'
```

The ARM64 T2 matched the frozen Python decision on all 104 eligible held-out rows, including 33 warnings, and abstained on all seven warmup rows. The maximum absolute difference in decision score was 6.67 × 10⁻¹⁶. A separate eight-sample invocation on the live association emitted its first advisory at sample eight, with the measured-profile classification. The incremental scoring benchmark took 459 ns per observation across 250,000 iterations, with one 64-byte allocation per scored observation. Device reads, JSON output and model loading fall outside that timing. The trial used the existing association and generated no load. The temporary executables were removed. [Device replay and benchmark](evidence/t2-congestion-third-2026-11-30/device-demand-parity.txt) · [Live sampler output](evidence/t2-congestion-third-2026-11-30/device-demand-live.jsonl.gz)

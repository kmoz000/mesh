# Prospective 5 GHz service congestion forecast

The live seven-feature advisory **missed all three independently observed congestion episodes** on a 5745 MHz, 80 MHz WPA3 link. It issued zero false warnings in 18 quiet windows. In the preceding 6595 MHz holdout it warned before two of three episodes. The earlier quantized congestion head warned before all three in the new run, with one false warning. These sessions use different traffic and link profiles and have separate denominators. [Frozen trial plan](evidence/t2-demand-prospective5-2026-11-30/plan.md) · [Complete comparison](evidence/t2-demand-prospective5-2026-11-30/result.json)

| Frozen forecast | Episodes warned / eligible | Positive warnings / windows | False warnings / quiet windows | Earliest warning before each onset |
|---|---:|---:|---:|---|
| Seven-feature advisory | 0/3 | 0/12 | 0/18 | None |
| Trained load threshold | 0/3 | 0/12 | 0/18 | None |
| Any nonzero encoded demand | 0/3 | 0/12 | 0/18 | None |
| Earlier quantized congestion head | 3/3 | 4/12 | 1/18 | 2.42 s, 6.44 s, 3.03 s |
| No warning | 0/3 | 0/12 | 0/18 | None |

The root T2 ran the production sampler and independently timed source-bound, exact 1 KiB TCP echoes to the relay. Both used one kernel clock. Of 1,240 attempts, 1,156 echoed correctly. Among the successful attempts, 164 exceeded 10 ms. Each rolling congestion onset was triggered by three slow successful echoes. The separate three-consecutive-failure rule identified two outright service outages during the session. The evaluator censored 26 RF windows. The seven warmup rows preceded 56 live advisories, all marked `unvalidated_shadow`. Every decision agreed with the frozen Python scorer and the maximum absolute score difference was 2.23 × 10⁻¹⁶. [RF rows](evidence/t2-demand-prospective5-2026-11-30/rf.jsonl.gz) · [Echo attempts](evidence/t2-demand-prospective5-2026-11-30/service.jsonl.gz) · [Independent service labels](evidence/t2-demand-prospective5-2026-11-30/oracle.json.gz)

The stock 30 Mbps TDMA limit remained in effect. Each moderate transfer delivered 10.22 Mbps. The three four-stream transfers delivered 29.48, 29.49 and 29.56 Mbps, and the middle transfer ran in reverse. The model's encoded sum of TX and RX byte deltas was zero in all 12 positive windows and all 18 quiet windows. Its decision score in positive windows ranged from −1.193 to −0.864 against a warning threshold of 1.051. The radio's cumulative receive count rose from 12,862 to 40,978,603 bytes. The model therefore had poor separation at this link's traffic scale. This trial used the previously frozen feature transform, coefficients and decision thresholds throughout. [Receiver counters](evidence/t2-demand-prospective5-2026-11-30/traffic.json) · [Workload timing](evidence/t2-demand-prospective5-2026-11-30/markers.gz)

The private SAE/PMF AP shared the vacant root 5 GHz channel and used the direct AP interface to reach its authenticated relay station. The relay's vacant stock radio temporarily changed from 5580/80 to 5745/80 under its local restoration guard. A preliminary setup encountered a private file ownership error and a legacy supplicant rejected a per-network SAE option; neither setup generated qualification traffic. The measured run used a separate supplicant with SAE H2E configured at the supported global scope inside its private configuration. Three exact echoes and a receiver transfer passed before acquisition. The root removed the temporary AP, route, credentials and executables on completion. [Preflight](evidence/t2-demand-prospective5-2026-11-30/root-preflight) · [Authenticated peer and source route](evidence/t2-demand-prospective5-2026-11-30/smoke-route) · [Root restoration](evidence/t2-demand-prospective5-2026-11-30/root-restored)

### Reproduction

From the repository root, recompute the outcome from the raw samples, then score the frozen live advisory and baseline decisions. The collected runtime uses an ephemeral interface name, preserved in both streams.

```sh
d=docs/validation/evidence/t2-demand-prospective5-2026-11-30
python3 tools/field-service-eval/evaluate.py --trace "$d/rf.jsonl.gz" --service "$d/service.jsonl.gz" --service-interface capkfbfffnk1 --source 198.18.88.1 --destination 198.18.88.2:5206 --model internal/predict/rule_student.bundle --role holdout --provenance controlled --outcome congestion --output /tmp/camesh-5ghz-oracle.json
python3 tools/field-service-eval/live_demand_score.py --rf "$d/rf.jsonl.gz" --service "$d/service.jsonl.gz" --model docs/validation/evidence/t2-congestion-third-2026-11-30/frozen.json --earlier docs/validation/evidence/t2-congestion-transfer-2026-11-30/congestion.bundle --oracle /tmp/camesh-5ghz-oracle.json | diff - "$d/result.json"
```

Independent relay readback confirmed the original 5580 MHz/80 MHz stock AP was enabled with zero clients, Ethernet carrier was up, and the existing 6 GHz association, configuration digest and boot ID matched preflight. The private station, test IP address, both listeners, scoped firewall rules and staged credentials were removed. [Relay restoration and guard receipts, commit a106c60](evidence/t2-5g-demand-relay-2026-11-30/)

### High-resolution counters for subsequent captures

`cameshd predict-sample -service-demand` now also emits `station_traffic.interval_ns` from the monotonic sample clock. Each measured direction, `tx` or `rx`, has the driver's cumulative `counter_bytes`, its `counter_bits` width, `delta_bytes` and floating-point `bits_per_second`. An idle measured direction reports zero. An unavailable direction is omitted. The first sample, a sampling gap, an unconfirmed association, reassociation or a counter epoch change produces no interval. Comparable 32-bit rollover uses the same wrap convention as the V2 feature extractor.

These additional fields preserve measurements below the frozen normalization's first nonzero step of about 31.25 Mbps. A regression test exercises simultaneous 15 Mbps TX and 30 Mbps RX, for which the old feature values are both zero. The seven-feature model still consumes its original Q8.8 inputs. The archived run above contains only a raw RX counter per sample, so its TX rate cannot be reconstructed from those rows. [Counter and rate regression tests](../../internal/predict/traffic_interval_test.go)

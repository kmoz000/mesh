# Native-rate congestion forecasts on a private 5 GHz T2 link

The frozen native-rate model forecast 2/3 eligible congestion episodes and warned on 4/32 quiet windows in the fresh 150-second holdout. The simple threshold forecast 1/3 episodes with 7/32 quiet warnings. The native-rate model met the prespecified gate for opt-in advisory evaluation.

## Prospective holdout

Evaluation covered 1,500 service attempts, 76 RF observations and 69 common forecast rows. The oracle classified 12 positive and 32 quiet windows and censored 25. The independent three-consecutive-failure metric recorded 2 outage starts.

| Predictor | Episodes warned | Positive windows warned | Quiet windows warned | Earliest lead per warned episode (s) |
|---|---:|---:|---:|---|
| Native-rate logistic model | 2/3 | 4/12 | 4/32 | 2.38, 6.13 |
| Native total-rate threshold | 1/3 | 2/12 | 7/32 | 4.13 |
| Frozen seven-feature head | 0/3 | 0/12 | 0/32 | — |
| Earlier quantized head | 2/3 | 4/12 | 9/32 | 2.38, 6.13 |
| No warning | 0/3 | 0/12 | 0/32 | — |

## Development

Evaluation covered 1,321 service attempts, 67 RF observations and 60 common forecast rows. The oracle classified 12 positive and 23 quiet windows and censored 25. The independent three-consecutive-failure metric recorded 3 outage starts.

| Predictor | Episodes warned | Positive windows warned | Quiet windows warned | Earliest lead per warned episode (s) |
|---|---:|---:|---:|---|
| Native-rate logistic model | 3/3 | 6/12 | 2/23 | 4.22, 7.42, 5.11 |
| Native total-rate threshold | 3/3 | 5/12 | 1/23 | 4.22, 7.42, 3.11 |
| Frozen seven-feature head | 0/3 | 0/12 | 0/23 | — |
| Earlier quantized head | 3/3 | 6/12 | 8/23 | 4.22, 7.42, 3.11 |
| No warning | 0/3 | 0/12 | 0/23 | — |

## Field protocol and reproducibility

The model uses four causal inputs derived from native byte counters: log TX Mbps, log RX Mbps, log total Mbps at the preceding sample, and the latest change in log total Mbps. Every log is log(1 + rate). The fitter uses class-balanced ridge logistic regression, with standardization, coefficients and warning threshold determined solely from development windows. Missing directions and timestamp or station-identity gaps break history. Neither service outcomes nor workload markers enter inference. The native load baseline receives an independently fitted threshold on the same development examples. The earlier seven-feature and quantized models retained their existing weights. [Preregistered protocol](evidence/t2-native-demand-5g/protocol.md) · [Frozen coefficients and thresholds](evidence/t2-native-demand-5g/frozen.json) · [Feature extraction and scoring](../../tools/field-service-eval/native_demand.py)

Development and holdout used separate lifetimes of a private WPA3 AP and station on the two T2s' 5745 MHz/80 MHz radios. Both retained the native 30 Mbps rate limit. Each scheduled attempt transferred a unique 1 KiB payload and checked the full echo, with a deadline of 80 ms. The source-bound service probes and AP-side RF sampler used the same boot and kernel clock. Rolling congestion required three delayed or failed probes in ten, with 10 seconds of observed quiet between episodes. A warning had to precede an onset by 2–10 seconds. Quiet labels required complete 12-second healthy lookahead. Consecutive service failures are reported separately.

During development, the independently recorded AP watchdog expired during the final quiet recovery. The raw archive preserves all 1,500 attempted echoes and 76 RF/missing observations. The conservative cutoff two seconds before the final positive AP-VIF readback retained 1,321 service attempts and 67 RF rows for evaluation, including all three completed saturated transfers. Model and native-load thresholds froze at commit `c1fe112` before the second BSS started. The release gate was specified before measuring the independent session. The initial holdout setup did not acquire any qualification samples; the verified endpoints were subsequently staged in a fresh, longer guard window. [Development cutoff receipt](evidence/t2-native-demand-5g/development/ap-expiry) · [Untrimmed RF and gap observations](evidence/t2-native-demand-5g/development/rf-all.jsonl.gz) · [Frozen comparison criterion](evidence/t2-native-demand-5g/freeze.md) · [Setup receipt](evidence/t2-native-demand-5g/holdout-setup.md)

The field samples cover two sessions on the same pair of T2s and stock-limited 5 GHz profile. Forecast windows overlap. The results describe controlled service congestion on this profile.

Replay the training fit and held-out score from the repository root.

```sh
p=docs/validation/evidence/t2-native-demand-5g
python3 tools/field-service-eval/native_demand.py fit --rf "$p/development/rf.jsonl.gz" --oracle "$p/development/oracle.json.gz" | diff - "$p/frozen.json"
python3 tools/field-service-eval/native_demand.py score --rf "$p/holdout/rf.jsonl.gz" --oracle "$p/holdout/oracle.json.gz" --model "$p/frozen.json" | diff - "$p/holdout/result.json"
```

[Holdout receiver and phase receipts](evidence/t2-native-demand-5g/holdout/traffic.json) · [AP-side cleanup](evidence/t2-native-demand-5g/holdout/root-restored) · [Service and RF evidence](evidence/t2-native-demand-5g/holdout/)

## Opt-in sampler

Run `cameshd predict-sample -native-service-demand -interface AP_IFACE -peer STATION_MAC -samples 30` on a Linux AP. After warmup the optional `native_service_congestion_advisory` field reports the frozen decision score, threshold, warning and model SHA-256. The sampler requires consecutive native TX and RX byte intervals from the same association. A missing direction, changed peer or interface generation, or interrupted cadence discards the lag. On QSDK, the sampler reads the active peer allocation for this AP BSSID and PHY. When available, `local_scheduler_limit_mbps` reports the lowest applicable radio, group and station ceiling. The label `matched_local_scheduler_profile_shadow` requires the measured board and firmware, 5745 MHz/80 MHz, and the same single-station, 30 Mbit/s scheduler configuration. Other or unknown configurations carry `unvalidated_shadow`. The label describes the local sampling conditions. The advisory does not actuate routing or radios.

The Go implementation reproduced all 69 eligible Python scores and warning decisions from the held-out physical trace within an absolute score tolerance of 1e-12. Seven warmup rows produced no advisory. Both devices returned to their original configuration after the hardware capture. The three saturated transfers delivered 29.81, 29.56 and 29.63 Mbit/s at the receiver; the abrupt forward burst produced the episode the native model missed. [Holdout parity test](../../internal/predict/native_demand_test.go) · [Frozen Python scores](../../internal/predict/testdata/native_demand_holdout.csv)

A separate read-only sample on the T2 root’s existing 6595 MHz/160 MHz backhaul verified the profile check in the running ARM64 executable. All five eligible scores out of twelve samples reported the actual 5,000 Mbit/s scheduler ceiling and carried the unvalidated shadow label. This run measured profile attribution without service-outcome labels. The temporary executable was removed. [On-device trace](evidence/t2-native-demand-5g/outside-profile-6595.jsonl.gz)

Both OpenWrt roles can run the sampler as a supervised companion. Set `wmesh.global.native_demand_enabled=1`, `native_demand_interface` to the AP interface, and `native_demand_peer` to the station MAC. Apply the UCI configuration and read the current advisory with `cameshd status -native-demand`. A missing peer clears its score. Readback rejects observations from a stopped publisher or after their five-second lifetime. [Controller, station loss, reassociation and reconfiguration](evidence/native-demand-procd/README.md)

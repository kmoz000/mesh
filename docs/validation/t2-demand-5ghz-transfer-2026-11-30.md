# Frozen service congestion advisory on a second physical AP profile

The seven-feature advisory issued **0 false warnings in 35 quiet windows** on a 5745 MHz, 80 MHz WPA3 AP. The earlier quantized congestion head warned in 27 of those windows. The tuned-load, traffic-present and no-warning baselines also had zero false warnings. Both observed disruptions followed deliberate AP shutdowns, leaving **zero independent congestion episodes** for measuring sensitivity or lead time. [Selection and scoring plan](evidence/t2-demand-transfer5-2026-11-30/plan.md) · [Per-window decisions](evidence/t2-demand-transfer5-2026-11-30/result.json)

| AP generation | Raw RF rows | Eligible forecasts | Quiet windows | Seven-feature false warnings | Earlier head false warnings |
|---|---:|---:|---:|---:|---:|
| First | 41 | 34 | 27 | 0 | 23 |
| Second | 22 | 15 | 8 | 0 | 4 |

The relay supplied AP-side features on PHY 2 from two separate interfaces and ifindexes. The physical station on the other T2 supplied 1 KiB TCP echo results through its source-bound Wi-Fi interface. Of 1,900 attempts, 1,824 preceded the conservative listener cutoff. Each AP generation warmed independently for seven samples. Fourteen subsequent forecasts were censored for timing, outage proximity or service coverage. The 35 quiet windows overlap. The seven-feature model stayed below threshold on all 49 eligible observations. The production Go scorer matched the reference decisions and scores within 10⁻¹², and marked every output `unvalidated_shadow`. [AP recordings](evidence/t2-ai-real-5g-client-2026-11-30/relay-raw.tar.gz) · [Station observations](evidence/t2-ai5-controlled-root-2026-11-30/raw/service.jsonl) · [Production scorer regression](../../cmd/wmeshd/service_demand_transfer_linux_test.go)

The AP's cumulative RX counters increased by 1,091,918 and 574,288 bytes respectively. The demand feature rounded to zero on every eligible row at that traffic level. This supplies evidence about false alarms under a light workload. It gives no estimate of congestion recall or of the model's benefit over a simple load threshold on this band.

The archive uses two kernel clocks. For a quiet classification, the entire 12-second lookahead had to remain observed and healthy over all clock offsets within ±2 seconds of nominal UTC alignment. We also included the bounds from each pair of ordered AP stops and station disconnects. A successful request in that association had to cross the AP before the AP was confirmed absent. Station-side disconnect detection followed AP teardown. Those bounds rely on matching the two deliberate shutdowns across routers. The intervals extended approximately 1.9 and 1.7 seconds respectively, inside the wider sensitivity range. There was no independently measured precision clock synchronization. We excluded every lookahead that could cross a stop or the client-side service cutoff. The two rolling-service onsets were within one second of the independently sampled station disconnects and occurred during runs of outright echo failures. [AP and station timing calculation](../../tools/field-service-eval/transfer_5g.py) · [Listener cutoff](evidence/t2-ai5-controlled-root-2026-11-30/censor.json)

The historical experiment's outages were already public in the project. Commit `35feca5` fixed the external-profile selection and criteria before computing the new advisory's result. The seven-feature weights and all baseline thresholds were unchanged from the prior 6595 MHz assessment. Reproduce from the repository root.

```sh
python3 tools/field-service-eval/transfer_5g.py | diff - docs/validation/evidence/t2-demand-transfer5-2026-11-30/result.json
# Linux
go test ./cmd/wmeshd -run '^TestServiceDemandExternalAPReplay$'
```

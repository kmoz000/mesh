# Native demand capture gate: public T2 receipts

The frozen four-feature native-demand model consumes **AP-side per-peer TX and RX byte deltas**, measured over 1.5–2.5 s intervals on the 5745 MHz/80 MHz, native 30 Mbps T2 profile. A negotiated PHY rate is not a payload counter. The service label must come from independently scheduled, source-bound 1 KiB TCP echoes on the same boot clock, with a complete future window. This is an input capability check, not a new model fit or transfer score.

| Public physical session | Native AP TX and RX | Independent timed service | Disposition |
| --- | --- | --- | --- |
| Native-demand development and holdout | Yes, in `station_traffic` with counter width, byte delta and interval | Yes, 1,500 echoes per session on the AP boot | Already used for fit and holdout; cannot serve as a new independent test. The gate accepts 60 and 63 fully covered warmed rows respectively. |
| Earlier 5 GHz prospective congestion and controlled AI5 sessions | AP `predict-sample` contains `rx_bytes` only; no AP TX byte stream | Yes, source-bound echoes, with cross-router time alignment in AI5 | Frozen native-demand inputs cannot be reconstructed. AI5 station-side `iw link` TX/RX counters have a different endpoint role and cannot replace AP-side intervals. |
| Other 5 GHz throughput receipts | Mostly per-phase radio or iperf snapshots, with no contiguous AP TX/RX 2 s counter stream paired to a 100 ms independent service series | Throughput service exists, not the same continuous 100 ms echo outcome | Not a compatible prospective holdout. |

The checked old holdout has 76 RF rows, 75 native intervals, 69 warmed model rows, and 63 rows with a complete 12 s service future. Its decompressed RF SHA256 is `70760cb91759bdeda91b02d5dded850efdfed802cadf509c71c707e3a938f110`; service SHA256 is `b5ebb91b2d9fd127c60eb361d7e19947eaacc38727de298d850f9afbaac05445`. These are the **previously scored** receipts, so this report makes no new accuracy claim. See [original result](t2-native-demand-5ghz-2026-11-30.md).

## Next collection gate

`tools/field-service-eval/native_capture_gate.py` checks AP type/ifindex, peer, 5745/80 and native 30 Mbps preflight, complete native TX/RX byte intervals and arithmetic, 2 s identity/cadence, matching boot, and exact source-bound service with a 12 s observed future. Save `iw dev AP_IF info`, the peer station row and TDMA readback in the `--ap-info` preflight receipt, and collect `predict-sample` with native intervals plus the AP-side 100 ms echo probe under the same kernel clock. Keep the raw failed probe attempts. Run this gate **before** assigning development/holdout roles or inspecting labels:

```sh
python3 tools/field-service-eval/native_capture_gate.py \
  --rf RF.jsonl.gz --service SERVICE.jsonl.gz --ap-info AP-PREFLIGHT.gz \
  --peer PEER_MAC --source 198.18.88.1 --destination 198.18.88.2:5206
```

The gate rejects missing TX bytes even if a PHY bitrate is present. It does not replace the existing oracle eligibility rules, prove radio conditions throughout a session from one preflight, or authorize scoring a session used for model selection. A new held-out physical session must be recorded after the model and comparison are frozen.

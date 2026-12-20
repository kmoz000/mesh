# Directional traffic and congestion forecasts on the T2 backhaul

On a new physical 6 GHz holdout the challenger warned before **2 of 4 slowdowns**, matching the existing native V2 model. Quiet-window warnings fell from **14/83 to 10/83**. Both models warned 9.03 seconds before a gradual relay-to-root slowdown and 8.90 seconds before a gradual root-to-relay slowdown. Both missed the abrupt increase in each direction. The models agreed on the first warnings, but the challenger warned in four of the 16 positive windows and V2 warned in eight. [Frozen protocol](protocol.md) · [Paired scores](comparison.json)

| Test | Existing V2 | Direction-invariant challenger |
|---|---:|---:|
| Eligible onsets warned in advance | 2/4 | 2/4 |
| Quiet warnings during forward moderate-only block | 6 | 5 |
| Quiet warnings during reverse moderate-only block | 6 | 5 |
| Quiet warnings outside the six traffic blocks | 2 | 0 |
| Eligible onsets warned across three earlier 5 GHz sessions | 6/9 | 0/9 |
| Quiet warnings across those 5 GHz sessions | 6/88 | 0/88 |

The new model uses the busier and quieter native byte rates, prior total demand and its positive change. It weights each training session and outcome class equally. One global threshold limits quiet warnings on the training captures. The challenger passed the prespecified comparison on this 6 GHz session. The three independent 5 GHz archives show why it remains an experiment. A global threshold discarded the detectable low-rate precursors on the 30 Mbit/s scheduler. The 6 GHz scheduler was configured for 5,000 Mbit/s. The installed model and routing policy remain in place. [Training and exact coefficients](../../../../tools/field-service-eval/demand-challenger/weights.json) · [Historical session replay](historical.json)

## What the service experienced

The two routers stayed on their original 6595 MHz, 160 MHz association and stock CPU configuration. The AP captured 148 RF samples at two-second intervals. Both programs made 141 warmed predictions. Twenty iperf3 process results verified the load direction, stream count, offered traffic and duration of every phase. The independent 1 KiB TCP echo completed 2,700 of 2,950 attempts within its 80 ms deadline. All 250 timeouts occurred in the two blocks with heavy relay-to-root traffic, with 127 in the gradual block and 123 in the abrupt block. The 108 authenticated Ethernet management checks all succeeded. Both original boots and wireless configuration hashes stayed in place and each endpoint returned both post-test Wi-Fi probes. [Capture and traffic receipts](capture.tgz) · [Service oracle](oracle.json.gz) · [Station coverage](capability.json) · [Ethernet witness](wired-management.jsonl.gz)

The model, weights, protocol and workload were committed at 58276e83 before the first holdout outcome. An initial endpoint smoke check found the server helper staged in the client's position. The test stopped before collection. The client was replaced with the previously verified binary (SHA-256 3763fee66e36c90c2345a6f36ec241a0faeea0c46258a25df84adef1a9b61f1b). The completed trial used a fresh service guard. The on-router challenger read the same RF output as the recorder through a FIFO and had no access to the service labels. Independent replay matched every emitted decision and abstention, including the model digest. Quiet-window counts use overlapping 12-second futures. [Source acquisition](collect.sh)

From the repository root, extract the archive to a fresh directory. Use the native capture and oracle commands from the [6 GHz capture procedure](../t2-native-demand-6ghz-transfer/README.md) with the extracted RF and service files. Run `python3 tools/field-service-eval/demand-challenger/score.py RAW_DIRECTORY ORACLE_JSON` to verify both heads. Run `python3 tools/field-service-eval/demand-challenger/historical.py` to reproduce the earlier 5 GHz comparison.

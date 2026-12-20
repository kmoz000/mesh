# Frozen V2 fixture scored on the one-hour T2 relay capture

The existing synthetic game's RSSI threshold fixture produced **zero false alerts across 3,584 seconds of eligible field coverage**. All 1,793 eligible predictions were class 0. The existing alert rule requires two consecutive class 2 predictions. The first seven observations warmed the model window. The remaining observations (sequences 8 through 1,800) all had quiet traffic labels. Duration is the elapsed capture uptime from first to last eligible prediction.

The relay-source 100 ms probe received all 36,000 replies on the same kernel boot. The audit required 12 seconds of future probe coverage and found zero outages. Scored rows matched labels by capture uptime and radio peer. This estimates observed false alerts for one retrospective idle interval on one device. Natural outage recall and lead time are unknown. All 1,800 observations lacked duration and survey counters, and the older status reader supplied no capture clock error bound.

The bundled weights reproduce the [previous synthetic simulation](t2-v2-shadow-inference-2026-11-29.md) payload SHA-256 `043357613134f3275cd79afa7ec066a59be041556b9a2c6f473f0c89c80c40c6`. The fixture uses a hand-built RSSI threshold. Its weights were fixed before this replay. The site's RSSI range and quiet labels had already been examined, so device/time holdout independence is unverified. The result measures offline behavior only.

## Reproduction

Use the raw relay files and hashes in the [field capture record](t2-field-hour-2026-11-29.md) and an empty output directory.

```sh
mkdir -p build/quiet-v2
go run ./tools/predict-v2-replay \
  -model docs/validation/evidence/v2-quiet-field/fixture.bundle \
  -input build/field-captures/2026-11-29/relay.jsonl \
  -output build/quiet-v2/scores.jsonl
python3 tools/field-ai-capture/audit.py build/field-captures/2026-11-29/relay.jsonl \
  --probe build/field-captures/2026-11-29/relay-probe.json \
  --labels-output build/quiet-v2/labels.jsonl
```

The replay writes a class only for a ready V2 window. The scores JSONL SHA-256 is `1c8c6a245b0b3839dbd9d3f5c0122f688aa929ea5159c8c617d5e63ebc933ec1`. The labels JSONL SHA-256 is `af8e226cf5f25bb842bd6ceffb4db8b63328756693be1219b892e1e547bbf0bc`.

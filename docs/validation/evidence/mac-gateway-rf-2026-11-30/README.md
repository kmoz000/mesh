# Mac Wi-Fi station to local gateway

The 140-second observation received 1,400 of 1,400 echoes by 80 ms. Median RTT was 4.216 ms, p95 was 5.267 ms and the maximum was 15.047 ms. Across 70 reads RSSI ranged from −57 to −55 dBm. The frozen fixture classified all 63 post-warmup samples as healthy. There were zero warnings on 57 eligible quiet windows. The final six samples lacked full future coverage. No outage occurred, so the run cannot estimate outage recall. Overlapping windows represent one station session. [Machine-readable scores](result.json)

This benchmark compares the previously published experimental RSSI threshold with later local-gateway ICMP delivery during ordinary use. The collector polled the associated CoreWLAN interface at two-second intervals. It verified the WLAN channel and gateway route at each read, the directly connected IPv4 router at both endpoints, and a separate interface for both T2 management routes. Only the ICMP socket generated test traffic. It was bound to both the Wi-Fi interface index and local source address. Each probe used a unique payload, a 100 ms scheduled interval and an 80 ms reply deadline. The sanitized trace retains actual monotonic acquisition and probe times.

Each score follows eight contiguous station reads. The only nonzero first-layer input column in the frozen RSSI fixture is the current RSSI. The scorer fixes that coordinate and evaluates the entire signed 16-bit domain for every other coordinate. It requires matching lower and upper bounds for every logit. The pre-existing warning requires two consecutive class-2 predictions. The clock used to timestamp radio reads also times the independent gateway probe.

A service episode starts at the first of at least three consecutive deadline misses. Eligible predictions have 12 seconds of future probe coverage and an unambiguous positive or quiet label for the 2–10 second lead window. Collection boundaries, nearby episodes, and excessive local send jitter censor labels. CoreWLAN redacted the AP identity, and the driver provided no observable association generation. The published scores describe station-to-gateway service. The shipped per-peer model abstains throughout. This collection provides no measurement of TCP congestion, T2 backhaul, or roaming performance.

From the repository root, reproduce the numerical result with

```sh
go run ./tools/mac-rf-fixture \
  docs/validation/evidence/mac-gateway-rf-2026-11-30/trace.json \
  docs/validation/evidence/v2-quiet-field/fixture.bundle
```

The collection code accepts a new output path on macOS. It writes timestamps, RSSI, TX PHY rates and ICMP results, without storing network identifiers. [Previously frozen fixture and alert rule](../../t2-v2-quiet-field-replay-2026-11-29.md)

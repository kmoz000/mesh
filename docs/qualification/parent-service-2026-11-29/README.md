# Direct-backhaul parent service endpoint qualification — 2026-11-29

This was one explicit, bounded trial of the opt-in HTTP parent-service sampler on the existing two-T2 direct backhaul. No parent change, daemon deployment, or persistent configuration change was made. It does **not** qualify alternate-parent selection or a production throughput target.

## Exact path and scope

- Relay `G1TK7EY00023A`, boot `ca6c9a17-1b59-4e82-9844-dee69d2c5a70`: `wmbhsta0` had `10.98.98.2/30`, `wpa_state=COMPLETED`, SSID `wmesh-bh`, BSSID `02:03:7f:12:dd:df`, frequency 6595 MHz. `ip -4 route get 10.98.98.1 from 10.98.98.2` used `wmbhsta0` before and after.
- Root `G1TK7EY000506`, boot `f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35`: `br-lan` had `10.98.98.1/30`. `ip -4 route get 10.98.98.2 from 10.98.98.1` used `br-lan` before and after.
- Both installed `/usr/sbin/wmeshd` binaries retained SHA-256 `921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647` before and after.
- Root ran temporary `wmesh-measure-endpoint` on `10.98.98.1:42187`, exact resource `/probe.bin`, exact body/range size 32 MiB. A temporary INPUT rule accepted only TCP from `10.98.98.2` to `10.98.98.1:42187` on `br-lan`. A router-local 180-second cleanup guard was started before the rule.
- Relay ran `tools/parent-service-probe` with explicit expected BSSID, SSID and frequency. It invokes `LinuxParentServiceSampler`, whose live path checks the association, source address and exact route before POST, between POST and GET, and after GET. POST requires nonce and full-byte receipt; GET requires the exact range and byte count. The sampler binds TCP to `10.98.98.2` and has a three-second deadline.

## Measurement

At `2026-11-29T06:07:06Z`, one 32 MiB POST from relay to root and one 32 MiB GET from root to relay succeeded. The [raw sampler output](parent-endpoint-sample.json) reports 654,470,457 bit/s upload, 594,802,622 bit/s download, and 1,872,023 ns TCP connect time. These are short HTTP goodput samples including connection and request overhead, not maximum PHY or sustained iperf3 throughput.

Four independent 100 ms source-bound ICMP traces covered the sample for 20 seconds, with 200/200 replies, zero scheduler misses, and valid timing in each direction:

| Trace | Path | Median RTT | p95 RTT | Maximum RTT |
| --- | --- | ---: | ---: | ---: |
| [Relay radio](parent-endpoint-relay-radio.json) | `10.98.98.2 → 10.98.98.1` | 1.721 ms | 2.983 ms | 4.367 ms |
| [Root radio](parent-endpoint-root-radio.json) | `10.98.98.1 → 10.98.98.2` | 1.928 ms | 3.090 ms | 4.051 ms |
| [Relay management](parent-endpoint-relay-management.json) | `10.255.255.39 → 10.255.255.38` | 2.730 ms | 4.348 ms | 5.672 ms |
| [Root management](parent-endpoint-root-management.json) | `10.255.255.38 → 10.255.255.39` | 3.226 ms | 4.634 ms | 8.301 ms |

The management traces use `wantastic0` addresses and are an independent reachability check; they do not establish an independent physical uplink.

## Cleanup

At `2026-11-29T06:08:04Z`, the endpoint process was killed, the scoped rule was deleted and verified absent, and both temporary binaries were removed. `netstat` showed no listener on port 42187. The association and routes remained unchanged. The installed daemon hashes matched their initial values.

## Reproduce

Build the opt-in endpoint and probe for Linux ARM64 using `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build` from `./cmd/wmesh-measure-endpoint` and `./tools/parent-service-probe`. Run only with an explicitly bound endpoint, exact expected association, matching transfer size, source-bound route and a scoped timed firewall guard. The raw JSON files here preserve the measured packets and result.

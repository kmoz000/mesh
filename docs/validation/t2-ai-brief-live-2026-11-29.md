# Brief live field AI capture under router traffic — 29 November 2026 UTC

A single read-only 60-second relay capture ran after the guarded four-address
trial had cleaned up. The [guard script](../../tools/field-ai-capture/brief_live.py)
verified both router boots, installed daemon SHA-256, exact relay BSSID and
WPA association, source-bound radio routes, root iperf3 listener, and agent
status before starting. It staged bounded collector and probe binaries in one
unique relay `/tmp` directory. Neither daemon, radio, TDMA cfg, qdisc, route,
firewall nor model action was changed. The first preflight at 17:22:40 UTC
aborted before staging because its expected agent status boot was stale; the
successful run recorded the current status boot and required it to stay fixed.

The complete [raw evidence and SHA-256 manifest](evidence/t2-ai-brief-20261129/)
includes status capture, device-bound radio probe, iperf3 JSON, V2 feature
replay, independent outage audit, preflight abort and post-cleanup readbacks.
The main raw hashes are:

| File | SHA-256 |
| --- | --- |
| `capture.jsonl` | `4cdcb53ab9f75eb9182137946fc74a708acc70800dfd5ac69160d53b641338ff` |
| `probe.json` | `f775515b522d3bec03d0d51e05dcc02db4412a22017a0333bfa4e10d11d19e6e` |
| `traffic.json` | `e6df7c5049cf1360e1e3e4ad110761230184a56e09ead934cab7d01ee2188f5f` |

The relay-to-root probe bound **10.98.98.2** and **wmbhsta0**, sent one packet
per 100 ms, and received **600/600**, with zero scheduler misses and valid
timing. A 15-second, two-stream relay-to-root TCP run from the same source
delivered **1,344.6 Mbit/s receiver goodput**. The probe had 150 replies in
the iperf3 window; its p95/p99 round-trip times were 3.62/4.16 ms. This is a
short router link measurement, not client throughput, one-way hop latency or
a maximum capacity claim.

The field capture contains **30/30 valid agent status rows** and seven status
snapshots whose status timestamp falls inside the TCP window. The daemon
reported **0 anomaly and 0 degrading flags** across all 30 rows. The
independent audit produced **24 negative precursor labels**, zero positive
labels and zero path outages. All 30 status rows explicitly report TX/RX rate,
TX packets/retries/failures and TX/RX byte counters as available. TX/RX
duration counters and survey remain unavailable in **30/30** rows, so the V1
model input was incomplete. The production `predict.ExtractV2` replay emitted
30/30 27-channel shadow feature rows with schema hash
`dd54c7bc65ca26c884e9b303881d54059caf18cc03026ccd0a4205c0f5add8c7`,
zero counter resets and zero timing gaps. It did not perform V2 inference;
the live daemon was not configured to emit a V2 shadow trace.

The relay **kernel boot** stayed
`ca6c9a17-1b59-4e82-9844-dee69d2c5a70` from the earlier one-hour capture
through both checks of this run. Root kernel boot stayed
`f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35`. Both installed daemon binaries
stayed at SHA-256
`921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647`.
The relay **agent status boot**, a separate process identity, changed from
`42e3398419b05dc9` in the earlier capture to `a19692a20fc7d762` before
this run, then remained constant pre/post. Its reported uptime implies a
start near **03:34:44 UTC**; the exact restart cause was not established from
the available device log. Post-cleanup readback confirms the original BSSID,
WPA completed, source route, root listener and absent temporary directory.

The run establishes counter and feature availability under one quiet,
loss-free load interval. It cannot measure recovery recall, V2 classifier
false alarms, client roaming, MLO survival or sustained peak throughput.

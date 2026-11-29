# T2 one-hour idle-path field capture, 29 November 2026 UTC

The production v0.1.0 single-link T2 pair remained unchanged. Read-only
`field-ai-capture` sampled each node every two seconds while separate
source-bound `t2-probe` processes sent ICMP every 100 ms over the backhaul.
Neither capture injected a radio fault or generated a throughput load.
The raw JSONL and probe JSON are retained in the integration workspace's
ignored `build/field-captures/2026-11-29/` directory.

| Direction / role | Status samples | 100 ms probes | Loss | RTT p50 / p95 / p99 / max |
| --- | ---: | ---: | ---: | ---: |
| Relay agent `10.98.98.2` → root `10.98.98.1` | 1,800/1,800 valid | 36,000/36,000 replies | 0% | 1.731 / 3.171 / 4.465 / 14.256 ms |
| Root controller `10.98.98.1` → relay `10.98.98.2` | 1,800/1,800 valid | 36,000/36,000 replies | 0% | 2.162 / 3.162 / 4.546 / 22.955 ms |

The relay probe's scheduler reported `timing_valid=true`, zero missed sends,
and maximum send lateness 10.004 ms. The status and probe boot IDs matched.
The audit found zero three-probe traffic outages and 1,794 eligible negative
label rows, with **no positive fault labels**. All 1,800 relay status rows
lacked TX/RX duration counters; none formed a complete input for the current
v1 on-device model. The AI model remained disabled. None of the 1,800 relay
link snapshots carried an anomaly or degrading flag during this stable run;
this is an observed deterministic-rule false-alarm count for one idle-path
hour, not fault recall. Signal ranged from
−43 to −41 dBm, with median −42 dBm. The last-used PHY rate fields ranged
from 1,105.6 to 1,987.2 Mbit/s TX and 600 to 6,376 Mbit/s RX. These are
not loaded TCP throughput measurements.

The root probe also reported `timing_valid=true`, zero missed sends, and
maximum send lateness 13.251 ms. The root status and probe boot IDs matched.
All 1,800 root controller snapshots reported one active agent, zero stale
agents, one link and one backhaul link. The root runs the controller role,
so its status has topology and remote reports rather than local station RF
model inputs. Its probe found zero three-probe traffic outages.

This confirms idle-path reachability and latency on one single-link pair for
one hour. It does not test fault recovery, parent switching, MLO survivor,
client roaming, wired failover, loaded latency, or client goodput. With no
fault labels and no complete v1 RF windows, it cannot establish field AI
accuracy.

| Artifact | SHA-256 |
| --- | --- |
| Relay status JSONL | `34bca748608dfffdcb3541d963a1f7ccb8dee14eab0d46e90b1835c228cf8366` |
| Relay probe JSON | `e623105d461fcc7e74debfc35026f7cd9f8e73ea50acb66a0b0a9a623b7c7de9` |
| Root status JSONL | `dbdccac96fa3fc8748fa039a15698b7a48ccdd4dbe3639116d92262f0ce01512` |
| Root probe JSON | `da988f43b657accc9d446a7b4ad308f80a4fb3ab46eda31ca747a7e4a0d9288c` |

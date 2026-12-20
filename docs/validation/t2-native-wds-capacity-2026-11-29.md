# T2 native WDS-only capacity and admission-time TDMA, 29 November 2026

## Fixture and controls

Two live T2s used the latest guarded production `cameshd backhaul form`
(binary SHA-256
`dbc36276017706a86730bea2ca81c3cb46dfc0ecccf87fddd7ab0eef0810b0a3`)
to join relay `.39` to root `.38` on a private WPA3-SAE/Multi-AP/WDS 5 GHz
BSS at 5745 MHz/80 MHz. Root's isolated bridge held only its AP and
per-station `ath4.sta1` port, with `198.18.88.1/29`. Relay's isolated bridge
held only its four-address `csta88` station and a veth client namespace,
with client address `198.18.88.3/29` and MAC `02:ca:fe:88:00:03`. **No trial
VLAN, Ethernet uplink or failover Manager was present.** Root independently
saw the client's MAC in its FDB on `ath4.sta1` throughout the measurements.
The production management/6 GHz paths remained available.

Both radios began with stock TDMA tuple `1 0 30 64 0 1000`. Each radio used
an independent 100-second local rollback guard for the single TDMA speed
field, with exact tuple readback. Four-stream TCP iperf3 ran for six seconds
in each direction from the client, source-bound to `.88.3`, against root
`.88.1:5201`. The table gives the **receiver** result and sender
retransmissions from the raw JSON files. "Forward" means client→root;
"reverse" means root→client. Test durations, stream count, endpoint, client
MAC and channel were the same.

| Phase | Radio cfg root/relay | Effective root peer quota | Forward receiver | Forward retrans | Reverse receiver | Reverse retrans |
| --- | --- | --- | ---: | ---: | ---: | ---: |
| A1, original association | 30 / 30 Mb/s | 30 Mb/s | 29.340 Mb/s, 22,849,440 B | 22 | 30.074 Mb/s, 22,555,496 B | 0 |
| B, cfg changed live | 5000 / 5000 Mb/s | **still 30 Mb/s** | 30.038 Mb/s, 23,376,512 B | 1 | 30.131 Mb/s, 22,598,936 B | 0 |
| A2, cfg restored live | 30 / 30 Mb/s | 30 Mb/s | 30.037 Mb/s, 23,120,216 B | 3 | 30.166 Mb/s, 22,625,000 B | 0 |
| B2, fresh AP/STA admission after cfg raised | 5000 / 5000 Mb/s | **5000 Mb/s** | **1,268.789 Mb/s, 951,957,192 B** | 186 | **1,336.936 Mb/s, 1,002,721,176 B** | 684 |

Root's QSDK stats during B showed the group and actual peer still at
`limit_mbps:30 Mbps` with a 251,658-byte quota, even though both radios'
`cfg` read back 5000. For B2, root applied 5000 **before creating its new
AP**, and relay applied 5000 **before forming its new station**. Root then
read both effective group and peer at 5000. The B2 station reported a
5201.6 Mb/s PHY rate and client TCP preflight passed 5/5 before iperf.
This isolates an **admission-time TDMA quota latch** on this QSDK image:
changing radio cfg while a peer is already admitted did not update that
peer's effective limit.

A concurrent source-bound 100 ms TCP connect probe (80 ms timeout) measured
control connection responsiveness under iperf load, not per-hop ICMP RTT.
It connected 84/140 in A1, 96/140 in B, 108/140 in A2 and **140/140 in
B2**. Its median successful connect time was respectively 19.740, 22.910,
23.660 and 6.543 ms; B2 p95 was 13.550 ms. These loaded samples cannot be
used as idle mesh latency claims.

The eight raw iperf JSON files, four probe CSVs, and preflight receipts are
in [`relay-raw.tgz`](evidence/t2-native-wds-capacity-2026-11-29/relay-raw.tgz).
The root companion report contains its independent exact-port FDB, peer
quota, radio guard and cleanup readbacks. No private SAE credential is in
the evidence.
The companion artifact is
[`t2-native-wds-capacity-root-2026-11-29.md`](t2-native-wds-capacity-root-2026-11-29.md)
(root commit `35bcbe1`).

## Rollback and invalid final probe

Both radio cfg tuples were restored to `1 0 30 64 0 1000`, and relay
readback showed stock 30 Mb/s. Relay explicitly removed its station,
client namespace and private bridge; `ath1` returned to 5580 MHz/80 MHz,
Ethernet carrier remained `1`, management and 6 GHz routes remained on
their original interfaces, and boot ID and wireless config hash matched
preflight. Root independently restored its AP and TDMA state.
Root observed that its still-admitted B2 peer retained effective 5000
immediately after radio cfg returned to 30, consistent with the same
admission-time latch in the reverse direction.

A requested final stock-30 fresh-association probe did **not** complete.
The relay test fixture had reused a static ownership token; its earlier
300-second watchdog woke during the later B2 fixture and removed the
new station/client. The final `backhaul form` timed out after that cleanup,
so it provides no effective-peer-30 observation and no throughput figure.
The fixture now uses a unique token per arm, passed to its watcher. A local
regression verifies that a stale watcher cannot own a later fixture.
This fixture fault occurred after all B2 data and both radio cfg restore
receipts were captured; it does not change the completed A1/B/A2/B2 results.

The measured peak for this virtual four-address client was about
**1.27 Gb/s forward and 1.34 Gb/s reverse**, below the proposed 2–3 Gb/s
same-room target. It does not qualify a consumer client, physical roaming,
320 MHz operation, or a production-wide throughput claim.

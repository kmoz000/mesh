# Mixed-load Wi-Fi congestion forecasts on the physical T2 backhaul

The unchanged on-device model warned two to ten seconds before **2 of 4 eligible service slowdowns**. It also warned in **14 of 83 eligible quiet windows**. This campaign used two abrupt demand increases, two gradual ramps and two moderate bursts that ended before heavy load. Both gradual ramps were predicted, with earliest warnings 9.90 and 8.80 seconds before onset. Both abrupt increases went undetected in advance. Eleven of the fourteen quiet-window warnings occurred during moderate bursts that ended without heavy demand. The independent TCP echo determined which events actually qualified. [Frozen schedule and method](protocol.md) · [All scores](score.json)

| Traffic during the block | Observed onsets | Eligible onsets warned | Quiet windows warned |
|---|---:|---:|---:|
| Abrupt heavy traffic | 2 | 0/2 | 0/0 |
| Moderate then heavy | 2 | 2/2 | 0/0 |
| Moderate then idle | 0 | 0/0 | 11/25 |
| Warm-up, recovery or tail | 0 | 0/0 | 3/58 |

The 5 GHz total-rate comparator, applied offline outside its validated scheduler setting, warned before 2/4 eligible onsets and in 16/83 quiet windows. The on-device scheduler-specific rule emitted 0 decisions. The forecast ran in advisory mode. A quiet-window count uses overlapping twelve-second futures. It cannot establish a long-term false-alarm rate per router-day. [Per-block event assignments](patterns.json) · [Independent service labels](oracle.json.gz)

On the 6595 MHz, 160 MHz backhaul, the AP recorded 148 RF rows, 147 native bidirectional byte intervals and 141 warmed predictions. Independent replay verified the emitted model scores and scheduler rule coverage. The TCP client received the expected 1 KiB reply on 2,950 of 2,950 attempts. 306 took over 10 ms. Maximum scheduling lateness was 10.029 ms. The monitor returned the relay identity and wired carrier on all 108 checks. Both T2s retained their boot and wireless configuration and returned both final source-bound pings. [Capture and traffic receipts](capture.tgz) · [Capture verification](capability.json) · [Management monitor](wired-management.jsonl.gz) · [Root readback](root-after) · [Relay readback](relay-after)

Use the existing 6 GHz replay commands on the extracted archive, then run `python3 by_block.py raw oracle.json score.json` to reproduce the table. [Replay commands](../t2-native-demand-6ghz-transfer/README.md)

# Application deadline replay on Linux ARM64

The normal `cameshd radio calibrate -` command found **no qualifying 2 Gbit/s operating point** in eight measured relay-to-root windows. For the separately declared service fallback, the highest tested offer with two passing repeats was **1.0752 Gbit/s**, delivering **1.072843 and 1.073144 Gbit/s**. The tests used one existing 160 MHz link, four bulk TCP processes with two streams each, and a concurrent 1 KiB TCP echo transaction. They establish this measured operating point for that transaction and workload.

| Bulk offer | Received Gbit/s | Application p95 ms | Echoes within 80 ms | Bulk TCP retransmissions |
|---|---:|---:|---:|---:|
| Stock unpaced, A1 | 1.346251 | >80 | 28/160 | 0 |
| Paced 2.1000, B1 | 2.096451 | 17.811 | 160/160 | 844 |
| Paced 2.1000, B2 | 2.096459 | 20.224 | 160/160 | 362 |
| Stock unpaced, A2 | 1.378030 | >80 | 27/160 | 15 |
| Paced 1.6800 | 1.676354 | 12.136 | 160/160 | 0 |
| Paced 1.3440 | 1.341805 | 10.798 | 160/160 | 0 |
| Paced 1.0752, first | 1.072843 | 9.582 | 160/160 | 0 |
| Paced 1.0752, repeat | 1.073144 | 9.278 | 160/160 | 0 |

Each original scheduled transaction contributed one outcome. The stock windows had 264 failures/timeouts and one complete response after 80 ms. Their 95th ranks were beyond the deadline. Both 2.10 Gbit/s offers delivered over 2 Gbit/s but exceeded the 10 ms p95 and retransmission limits. The fallback required 98% of each paced offer, 160/160 on time, full-schedule p95 at most 10 ms and zero retransmissions in two repeats. No intermediate capacity is inferred.

The `abba` input covers the first four windows under the 2 Gbit/s floor. `joint` includes all eight with that same floor; its `retain_baseline` is a refusal to promote any point. `fallback` includes the same eight raw windows with the separate fractional floor and returns `restore_service_budget` for the sole application-qualified rate. For all three, `campaign.py` uses the original field scorer to independently validate TCP settings, peer/path, clock continuity and enclosure within the common bulk interval before exporting the complete application schedule.

Recreate each input by running `python3 campaign.py ../t2-reverse-application-service abba` (or `joint` / `fallback`). Compare normal command output against the corresponding `.result.json`. The recorded Linux ARM64 executable was built from 8f34ff4c using Go 1.27.3, `CGO_ENABLED=0`, `-trimpath -ldflags='-s -w'`. SHA256 was `e144da8c39dfed0110de25c16d80ca8b0a952f68b38c9a41c7cf0269e0344f6a`. It ran in a network-disabled ARM64 BusyBox container. Physical traffic was acquired previously; this replay did not contact the routers.

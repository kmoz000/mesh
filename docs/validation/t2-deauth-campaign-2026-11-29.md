# T2 single-link deauthentication campaign, 2026-11-29 UTC

Two QSDK T2 routers were observed at overlay addresses 10.255.255.38 (AP/root) and 10.255.255.39 (station/relay). The single 6 GHz backhaul was EHT160 at 6595 MHz, AP BSSID `02:03:7f:12:dd:df`, station `00:03:7f:12:1b:1b`. This campaign deliberately deauthenticated that station once per trial. The root and relay boot IDs stayed `f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35` and `ca6c9a17-1b59-4e82-9844-dee69d2c5a70`. Both running `wmeshd` executables hashed `553ce611a69bcaf72472cdfa7ef6cbe6064d946a5a8c1417e05d0be7b0912a95`. The root/relay probe executable hashed `8f1d4c34fdd1bd2f1095c78805af1a45b37c25a785df8a6fd7f645f72c99c5bd`; relay field capture executable hashed `7157c22ad693c88ea8b6020a048833da8a7c728701f232f66a906f56f04c8afa`.

Guard code: `df08fb0b40c2a386d01ceea229cb2600dba2efcd` plus audit precision correction in this commit. A dry trial passed with 200/200 root probes answered, 0% loss, median RTT 2.208 ms, p95 3.221 ms, max 4.967 ms. The actual trials used a local detached relay watcher with 100 ms source-bound probe, 2 s field capture, fresh relay heartbeat receipt, root baseline checks, monotonic fault marker, 20 s root probe, stop-on-outage, and 10/20 s local recovery deadlines. Each actual trial observed an AP association drop and returned to baseline forwarding. There were no relay reconnect or service restart actions, no aborts, and no boot or daemon changes. Overlay management remained reachable after every campaign.

| Trial | Root fault UTC | Root probe loss | Longest no answer | Forwarding recovery to 3 replies | Root RTT p50 / p95 / max |
| --- | --- | ---: | ---: | ---: | ---: |
| live2927-1 | 02:39:50 | 2.0% | 400 ms | 1,151 ms | 2.18 / 3.70 / 660.8 ms |
| live2928-1 | 02:43:00 | 2.0% | 400 ms | 1,188 ms | 1.68 / 3.34 / 696.9 ms |
| live2928-2 | 02:49:43 | 2.0% | 400 ms | 1,217 ms | 1.71 / 4.16 / 726.1 ms |
| live2928-3 | 02:50:12 | 2.0% | 400 ms | 1,078 ms | 2.26 / 4.00 / 587.1 ms |
| live2928-4 | 02:50:40 | 2.0% | 400 ms | 1,131 ms | 1.72 / 4.32 / 640.3 ms |
| live2928-5 | 02:51:08 | 2.0% | 400 ms | 1,141 ms | 1.73 / 3.75 / 640.8 ms |
| live2928-6 | 02:51:37 | 2.0% | 400 ms | 1,170 ms | 1.69 / 3.65 / 680.1 ms |
| live2928-7 | 02:52:05 | 2.0% | 400 ms | 1,131 ms | 2.22 / 3.12 / 640.5 ms |
| live2929-1 | 02:54:15 | 2.0% | 400 ms | 1,137 ms | 2.26 / 3.61 / 646.6 ms |
| live2929-2 | 02:54:43 | 2.0% | 400 ms | 1,184 ms | 1.73 / 3.69 / 693.1 ms |

Across ten trials, forwarding recovery to three consecutive 100 ms replies was **p50 1,146 ms, p95 1,204 ms, max 1,217 ms** (min 1,078 ms). Every root probe had 200 transmissions, valid timing, zero scheduler misses, four unanswered samples, and a 400 ms longest unanswered run. The relay's independent probes reported 899/900, 5989/6000, and 1197/1200 replies for the three guards, with valid timing and zero scheduler misses. Relay polling at roughly one second missed some short association transitions; the AP association markers and 100 ms probes are the finer evidence.

Raw root marker and 100 ms probe files and relay probe/status capture files are preserved in the isolated worktree `build/candidate22-address-guard/build/deauth-campaign/build/live2927`, `build/live2928`, and `build/live2929` (plus `build/live2927-root-{events,probe.json}`). The root probe SHA-256 values in trial order are `a9afb8f8`, `486a9bf5`, `d508ddc7`, `4495833e`, `ecfaea82`, `6fb1c7aa`, `f466d334`, `767e1a1e`, `70369761`, and `468738a5` (prefixes); full hashes can be recomputed from those raw files. Relay probe SHA-256 values are `5a7e148c`, `7788d50a`, `69a252e5`; relay status capture SHA-256 values are `d58a2aea`, `3876691e`, `6e6bdb38`.

This is single-link recovery on one two-node pair under an injected AP deauthentication. It does not demonstrate MLO single-link survival, roaming between APs, wired-uplink failover, client throughput, or field AI accuracy. The deauthentication gives no RF precursor. Prior field capture had zero complete v1 AI feature rows because this QSDK driver did not expose required per-station TX/RX duration; these fault records must not be represented as positive AI accuracy labels.


# Candidate 22 independent management monitor, 29 November 2026 UTC

This read-only monitor ran during the guarded relay-first/root-second rollout of
source `22c49f1` to T2 routers `.39` and `.38`. Raw timestamped host ICMP logs
are retained outside Git in
`build/rollout-monitor-20261129/host-overlay-{38,39}-*.log` in the main worktree.
The host reaches both overlay addresses through `wantastic0`; its roughly
174–180 ms RTT includes the remote tunnel and is not Wi-Fi link latency.

| Window | Root `.38` | Relay `.39` | Evidence |
| --- | --- | --- | --- |
| 03:29:58–03:40:01, relay install and root preflight | 600/600 replies | 600/600 replies | `rollout.log` SHA-256 root `92f53507fbd45d0eff8666d1583f2f6523795b7e618603c7d04a85e0c40c5bd7`, relay `06cd8d2fc77854a3cdaa8a2dc8fbab6d008fa8256807486775a49861224edcf7` |
| 03:38:55–03:48:59, root install plus later management update | 586/600 | 598/600 | `rollout2.log` SHA-256 root `08165d5781afa211142af73d75901ed591c99154c8db22244960a969482b9b39`, relay `ba53911683203d1be029ec38462839f8a726ea2425e67d02395e8e300e77b942` |
| 03:43:02–03:45:01, fresh post-root window | 120/120 | 120/120 | `root-fresh120.log` SHA-256 root `23e9e5f2bba6011e775204572a2b0e67167477146b2ed9d831c713566f072add`, relay `ab757ae8de55cdca844786dc53c00c8ee2f231c48dbb9446a93e8939520b5ff4` |
| Post temporary SSH-rule cleanup, ending 03:47:38 | 20/20 | 20/20 | `postcleanup20.log` SHA-256 root `2c389b5fbeb186717af7c6c33417fe18ac3a37fc97ea33dc1f3b109c7c229ba3`, relay `04ddf6ed150ec10751f93fdaabfb54807a716b6d08d9191ca475515892e50c7` |
| 03:50:30–03:55:10, covering ten candidate AP deauth faults | 279/279 | 280/280 | `candidate-faults-window.log` SHA-256 root `7f6d54f73e4843bf2fb9085a209e29caea4cfc4c7d3af1128f01effce3eb8426`, relay `29ea5f734e538036dd7fd0c76060027831d8936516b0d352a0eb095be81902cb` |

During root install, host overlay probes missed one root reply at 03:41:48 and
two relay replies at 03:41:45 and 03:41:49. Both overlay paths recovered.
The source-bound 100 ms probes available for that phase ended just before
these misses, so they cannot attribute them to the Wi-Fi path. The fresh
post-root 120-second window and both directions of temporary backhaul SSH
subsequently passed. After temporary SSH rules were removed, separate
source-bound backhaul checks each returned 20/20 ICMP replies: root log SHA-256
`16b81843c7cb7f8bca201bfb01b679f1ecf59a709e75768d2f686ffbe2ad08bf`,
relay `b4a7c207691f353d46631f9b83ee27f0d048cf2ba85a5cf45fb128797f88ff2e`.

The first candidate fault-campaign preflight correctly failed before any
fault when root `wantastic0` disappeared at 03:48:27. Root logs show
`wantasticd` self-updating, stopping at 03:48:28, and restarting at 03:48:34;
the host missed 13 consecutive root overlay replies through 03:48:41. The
relay overlay stayed reachable. After recovery and a new preflight, the ten
faults ran at 03:50:36–03:54:51 with no host overlay probe loss on either node.
The management-agent update is a separate event and is excluded from mesh
recovery statistics.

At 03:57:05 both routers retained boot IDs
`f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35` (root) and
`ca6c9a17-1b59-4e82-9844-dee69d2c5a70` (relay), and both running
`wmeshd` executables hashed
`921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647`.
Root hostapd still marked the relay station authorized; relay WPA was
completed on BSSID `02:03:7f:12:dd:df`. Both `eth0` ports had carrier, no
candidate rollback guard remained active, and the management-agent PIDs were
unchanged throughout the ten faults after the root update. Persistent
independent host management was not established by the temporary backhaul
SSH rules, which were removed after rollout.

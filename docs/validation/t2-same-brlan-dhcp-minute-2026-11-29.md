# T2 same-bridge virtual-client minute trial (29 November 2026)

## What passed

The single guarded `sb29d` run attached a disposable veth client to the relay's **actual `br-lan`** and temporarily served `192.168.201.0/24`, while preserving relay management `192.168.200.2` and the associated 6 GHz backhaul. DHCP gave the virtual client `192.168.201.10/24`, router and server ID `192.168.201.1`, and a reachable DNS server `192.168.200.2`. The packet capture contains exactly one `.201.1` Offer and one `.201.1` ACK for the known client. It also contains two Discover packets from a second unknown MAC and no reply or `.200` offer in that capture window.

Both source-bound 100 ms probes ran for the full requested minute. The retained raw JSON contains **exactly 600 transmitted and 600 received replies per direction**, zero loss, zero scheduler misses, valid timing, and 59.900-second first-to-last send spans:

| Direction | Replies | p50 | p95 | Maximum |
| --- | ---: | ---: | ---: | ---: |
| Client `192.168.201.10` → root `10.98.98.1` | 600/600 | 1.767 ms | 2.727 ms | 5.619 ms |
| Root `10.98.98.1` → client `192.168.201.10` | 600/600 | 2.293 ms | 3.209 ms | 4.927 ms |

The relay guard reported healthy after setup and after both probes. Its timeline contains no failed predicate or `drift`. This qualifies a **one-minute virtual-client L3 forwarding path**, not an over-the-air AP client or sustained production behavior.

## Guard timing and rollback

The relay guard became ready at 18:17:33 UTC and marked the trial applied at 18:17:43. Its monotonic deadline was uptime `298844`. The wrapper began explicit cleanup at 18:18:54 (uptime `298840`, roughly 70 seconds after apply), marked `cleaning` immediately afterward, and the watcher logged `watchdog_cleanup` on reaching the deadline at 18:18:57 (uptime `298844`) while explicit cleanup was already in progress. The cleanup completed at 18:18:58 (uptime `298844`). This is **overlapping rollback**, not an observed path failure; it shows that copying traces before cleanup consumed nearly all of the 15-second collection margin. Root guard recorded `cleaned`.

At 18:19 UTC, postcleanup readbacks showed the original boot IDs and exact network, DHCP and daemon hashes, stock relay DHCP `.200.127–.251`, relay `br-lan=.200.2`, `wmbhsta0=.98.2` associated to BSSID `02:03:7f:12:dd:df`, no `.201` alias, namespace, trial rules or boot hooks, and no root `.201/24` return route. Relay `restored` verification and root route absence both passed. The retained [`raw evidence`](evidence/t2-same-brlan-sb29d/) contains the packet capture, decoded DHCP, raw probes, guard timeline/events, wrapper output, snapshots, and postcleanup readbacks. The deployed relay guard SHA-256 was `687a2d16d6ede2409db911f498ea127436310f5d1cea73f1bc9fd95b390676a6`; the deployed wrapper SHA-256 was `254e01d039d1dee1f6bfdd67ea1b5fd111becaa5ea0c390e3e632cad8aa5ff5d`. Exact deployed copies are in that evidence directory.

After rollback, host SSH to relay overlay `10.255.255.39` timed out and root's two overlay pings failed at about 18:21–18:22, while root still reached relay backhaul `10.98.98.2` in 2/2 probes at about 1.8 ms. At 18:23 direct relay SSH recovered without intervention. A later host 100 ms overlay probe received 20/20 replies; relay readback showed `wantastic0=.39/32`, overlay route via `wantastic0`, `wmeshd agent`, `wantasticd`, stock dnsmasq and Dropbear running, backhaul associated, unchanged boot/config hashes and no trial marker. The cause of this transient overlay interruption is unknown. The one-minute packet-path result does not establish uninterrupted management reachability.

After the live run, the source guard was tightened to mark `cleaning` before timeline logging and to wait briefly for explicit cleanup at its deadline. The source wrapper now invokes rollback immediately after both probes and active guard checks, before copying or scoring evidence; the trace checker now requires exactly 600 samples. These later changes passed seven Docker-isolated shell fault tests and the retained raw traces pass the tightened checker, but the revised cleanup order **was not live-tested**. No additional DHCP trial or radio mutation was run.

This veth test does not prove a physical `ath3` Wi-Fi client, roaming, MLO single-link survival, four-address bridging, client throughput, or a deployable DHCP migration. The QSDK radios and bridge ownership were not changed.

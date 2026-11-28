# Root retained MLO BSS isolation trial — 2026-11-28

This trial tested only whether the existing root MLD parent and its two retained link VIFs can be bridged and have their hostapd BSSes enabled without interrupting the established 6 GHz backhaul. It did **not** test MLO station association, link-loss survival, wired failover, or client traffic.

## Scope and guard

- Root T2 only; relay configuration stayed untouched. No VIF creation or deletion, radio restart, link fault, or persistent configuration edit.
- Root `wmmld0` was initially unbridged. Retained `wmml1` (ifindex 52, phy2) and `wmml3` (ifindex 53, phy4) were DOWN with no active BSS. The fallback `wmbh0` was on disjoint phy3.
- The [isolated guard](https://github.com/kmoz000/mesh/blob/experiment/bss-only-isolation/tools/t2-root-bss-only-guard.sh) SHA256 `4bbb01061fade96458d55e7f9f6e7d11eb3a6c37bbef7c06875805e52783ab08` pinned root boot ID, netdev identities, saved hostapd config hashes, stock APs, Ethernet default, and fallback ping. A detached local watchdog armed before the first bridge operation; it would remove BSSes in reverse order and detach the parent at 45 seconds if explicit cleanup failed or management was lost.
- Local mock tests exercised explicit stop, failed second ADD rollback, and failed REMOVE retry after parent detach. The disposable OpenWrt ARM64 VM passed explicit cleanup and automatic 30-second watchdog cleanup.

## Live window

| UTC | Event |
| --- | --- |
| 20:14:55 | Detached source-bound `10.98.98.1 → 10.98.98.2` probe started at 100 ms interval. |
| 20:15:07 | Guard reported both retained BSSes ENABLED; MLD parent attached to `br-lan`. |
| 20:15:13 | Both BSSes remained ENABLED and fallback ping passed. |
| 20:15:20 | Explicit stop removed both BSSes and detached the parent. |

The [compressed source-bound trace](evidence/bss-only-20261128/source100ms.json.gz) spans the full window and teardown: **900/900 replies, zero loss, `timing_valid=true`, zero scheduler misses**, maximum send lateness 8.24 ms. The uncompressed source trace SHA256 was `0de6048cb420b08b9e4d3adc3d691a5042446b7c4703c9be0a97e303bfcf6477`. The [phase record](evidence/bss-only-20261128/phases.txt) and [guard responses](evidence/bss-only-20261128/guard-responses.txt) record the ADD/REMOVE results and final empty BSS states. The [compressed host overlay trace](evidence/bss-only-20261128/overlay-100ms.txt.gz) spans the same window: root 3000/3000 replies and relay 3000/3000 replies at 100 ms, with zero loss on each path. Its uncompressed SHA256 was `30e384f6cac4b39830d0373650cbcbc06cc20e1e3b1d752cba1480d2c9dc8773`.

## Post-state and limits

The [compressed root post-state](evidence/bss-only-20261128/root-post.txt.gz), [compressed relay post-state](evidence/bss-only-20261128/relay-post.txt.gz), and [guard post-state](evidence/bss-only-20261128/root-guard-post.txt) show unchanged boot IDs and candidate21 ELF hashes, unique `10.98.98.1/30` on root `br-lan` and `10.98.98.2/30` on relay `wmbhsta0`, both default routes via `eth0`, relay station `COMPLETED`, and 3/3 fallback pings from each side. Root `wmmld0` was unbridged again, both link BSS states absent, stock APs ENABLED, guard inactive and watchdog exited.

This is a successful short root BSS coexistence trial. It does not establish that a relay can join the MLO AP or that traffic survives loss of one MLO link. Those remain release gates.

[SHA256SUMS](evidence/bss-only-20261128/SHA256SUMS) covers the raw and compressed evidence files.

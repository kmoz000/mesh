# Matched carrying-link RF suppression and link restoration

This follow-up used the same isolated OpenWrt 24.10.4 hwsim guest, rx-repair wmediumd, upstream testing-capable hostapd 2.11, OWE/PMF2 two-link MLD, and 50 ms source-bound service probe as the [initial comparison](t2-hwsim-rf-link-remove-2026-11-30.md). The [revised fixture](../../tools/t2-hwsim-rf-link-remove.sh) records the carrying link before any fault and aborts before RF suppression if that link differs from the declared target. Both links genuinely carried the pre-fault service in different runs. Link 0 and link 1 each received one matched control/treatment pair; two target-link-1 candidates selected link 0 and were retained as [aborts](evidence/t2-rf-link-remove-matched/) without an RF intervention.

For each successful run, the medium suppressed the selected carrying frequency for about 10 seconds. Treatment issued `LINK_REMOVE 4` on that unresponsive member after two seconds and `UPDATE_BEACON` on the surviving AP partner while suppression remained active. After RF restoration it explicitly sent `ENABLE` to the removed AP and refreshed the surviving partner beacon. Each control and treatment shared the same selected carrying link within its pair. The station began `COMPLETED` with `valid_links=active_links=0x3` and one initial `CTRL-EVENT-CONNECTED` per run.

| Carrying link | Arm | Strict RF-suppressed replies, whole window | Common late window, after two seconds | After RF restored | Final station masks |
| --- | --- | ---: | ---: | ---: | --- |
| 0 / 2412 MHz | RF-only control | 49/196 | 39/156 | 197/197 | `0x3 / 0x3` |
| 0 / 2412 MHz | removal treatment | 160/193 across early and late windows | 151/157 | 196/196 | `0x2 / 0x2` |
| 1 / 5180 MHz | RF-only control | 33/196 | 24/156 | 197/197 | `0x3 / 0x3` |
| 1 / 5180 MHz | removal treatment | 11/192 across early and late windows | 2/156 | 0/197 | `0x1 / 0x1` |

The table uses 100 ms edge guards and counts only replies received before the phase ended. The [analyzer](../../tools/t2-hwsim-rf-link-remove-analyze.py) reproduces the ordinary phase counts; the common late control window is `RF_DROP_START+2100 ms` through `RF_DROP_END-100 ms`. The sanitized [per-attempt traces and state snapshots](evidence/t2-rf-link-remove-matched/) preserve each attempt, marker, reply, and abort. Both `LINK_REMOVE 4` and partner `UPDATE_BEACON` returned `OK` in both treatment runs. The station reported `CTRL-EVENT-LINK-RECONFIG` and changed valid/active masks to the survivor alone without an MLD reassociation.

**Result depends on which link survives.** Removing failed link 0 left link 1 carrying nearly all late-window probes. Removing failed link 1 left link 0 marked valid/active, but service collapsed and remained unavailable after RF restoration; its final ping was 0/3. This falsifies the proposed generic recovery mechanism even though the link-removal announcement itself was accepted. No unrequested station reconnect occurred during the observed window; the only disconnect in each supplicant event log is the scripted local teardown.

Explicitly re-enabling the removed AP returned `OK`, and both AP interfaces were `ENABLED`, but the station did not restore the removed link: masks remained `0x2` or `0x1` at the final snapshot. In the link-1 treatment, service also remained down. Restoring two-link station membership therefore requires some further operation not demonstrated here, plausibly reassociation or a distinct link-addition mechanism; the experiment did not assume which. No normal production hostapd build or QSDK router was tested for `LINK_REMOVE` support.

The guest [cleanup receipt](evidence/t2-rf-link-remove-matched/guest-after.txt) shows no test namespace, hwsim module, medium process, or RF marker. All staged binaries and trial directories were removed after the sanitized evidence was copied.

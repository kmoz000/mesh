# hwsim link removal during a suppressed carrying member

This is one isolated OpenWrt 24.10.4 ARM64 hwsim comparison, with two separate runs of the same [fixture](../../tools/t2-hwsim-rf-link-remove.sh). Both used the rx-repair wmediumd binary (`2eae2328c2445c96d139118bf4e719a2c7b94ff36e0cbe40daf6b873816c40fc`), upstream hostapd 2.11 built with testing controls (`7e5549d18db4241a4aa2f2fe6cae77a5fb4a65ff05d905a7aa6fc1579cd0481f`), a two-link OWE/PMF-required hwsim MLD, and the same 50 ms source-bound service probe (`aa788b3f9bb6bfc95dc4a6a6f31f08588731a4b85d690fbf398e3461b527ad21`). The two arms differed only in whether the AP announced link removal while RF was suppressed. The vendor routers were not touched.

On a disposable guest with those three verified binaries installed at `/tmp/ca-rx-medium-fixed`, `/tmp/ca-hostapd-upstream`, and `/tmp/ca-t2-probe`, run `ARM=control MLO_HOSTAPD=/tmp/ca-hostapd-upstream sh tools/t2-hwsim-rf-link-remove.sh`, then the same command with `ARM=remove`. The trial script reinitializes only its hwsim namespaces between arms and removes them on exit. The exact guest script hash at execution was `75dbdf790a89705015c5803b46e82afd83d35528a723c2ba29b2f85324e9e820`; the committed script differs only in its first comment.

The medium selected the active payload frequency from its actual pre-fault data events and dropped all frames on that frequency for about 10 seconds. The control suppressed link 1 (5180 MHz); the treatment suppressed link 0 (2412 MHz). This difference limits a cross-run goodput comparison. In the treatment, after two seconds of RF loss, `LINK_REMOVE 4` was issued on the suppressed member and `UPDATE_BEACON` on the surviving AP partner; both returned `OK`. The upstream hostapd implementation advertises the other member's removal in the Reconfiguration Multi-Link element on a partner beacon. The station's own `CTRL-EVENT-LINK-RECONFIG valid_links=0x2` and debugfs masks confirm it processed the announcement while the removed member's RF was still blocked.

| Arm and strict phase | Replies / attempts | Station valid / active links | AP state |
| --- | ---: | --- | --- |
| Control baseline | 59/59 | `0x3 / 0x3` | both enabled |
| Control during RF loss | 48/197 | `0x3 / 0x3` | both enabled |
| Control after RF restoration | 196/196 | `0x3 / 0x3` | both enabled |
| Treatment baseline | 58/59 | `0x3 / 0x3` | both enabled |
| Treatment early RF loss, before command | 9/36 | `0x3 / 0x3` | both enabled |
| Treatment late RF loss, after command | 151/156 | `0x2 / 0x2` | removed AP disabled, partner enabled |
| Treatment after RF restoration | 197/197 | `0x2 / 0x2` | removed AP still disabled |

The analysis uses strict 100 ms margins around phase boundaries and counts a reply only if it arrived before the end of its phase. The source-bound station remained `COMPLETED`, OWE/PMF2 throughout each fault and observation. Its log has one initial `CTRL-EVENT-CONNECTED`, one `CTRL-EVENT-LINK-RECONFIG` in treatment, and only a locally generated disconnect during scripted teardown. This demonstrates continued single-link service without MLD reassociation during the observed period. **The original two-link topology did not return automatically after RF restoration**; valid/active masks remained `0x2` at the final snapshot roughly 11 seconds after the RF marker was cleared. Restoring the removed member by a further AP command was not part of this comparison.

The [sanitized evidence](evidence/t2-rf-link-remove/) retains per-attempt JSON, monotonic intervention markers, filtered medium data/drop events, control event metadata, AP/station snapshots, and final pings. Full supplicant and hostapd debug logs were excluded from the published artifact. The [analyzer](../../tools/t2-hwsim-rf-link-remove-analyze.py) reproduces the strict phase counts. After both runs, the two test namespaces, hwsim module, wmediumd process, and RF marker files were absent; the guest's original system supplicant remained.

This validates a capability-gated **hwsim/upstream hostapd testing mechanism**, not support in stock QSDK or proof of a production restoration policy. The within-treatment recovery is strong, but the control and treatment chose different carrying links and no randomized replication was run.

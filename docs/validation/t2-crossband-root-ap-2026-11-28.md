# Cross-band root AP pilot: link 1 BSS failed to enable

The proposed root-only MLO BSS pair is link 1 on `wifi1`/phy2 at
5745 MHz/80 MHz and link 3 on `wifi3`/phy4 at 5955 MHz/160 MHz. The
original `wmbh0` fallback remains on `wifi2`/phy3 at 6595 MHz. The trial
must neither associate the relay MLO station nor fault a link.

Read-only checks reached both T2s through router-side Ethernet SSH before
the trial. Later path review found the host's SSH forwards traversed the
relay overlay, so this was not independent host management. Root boot ID was
`f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35`,
relay boot ID was `ca6c9a17-1b59-4e82-9844-dee69d2c5a70`; both Ethernet
interfaces had carrier and default routes through `eth0`. Root retained
`wmmld0` (ifindex 37), `wmml2` (38), and `wmml3` (39); no `wmml1` existed.
All three radio parents reported `mld-phy0`. Root `wmbh1` and `ath1`
were on 5745 MHz/80 MHz, while `ath3` and `wmml3` were on 5955 MHz/160 MHz.
The stock root APs and relay `ath1`, `ath2`, and `ath3` each had zero
associated stations. Relay `wmbhsta0` was associated to root `wmbh0` at
6595 MHz and owned the sole `10.98.98.2/30`; its default route was Ethernet.

The first attempted 50-probe 100 ms fallback trace did not complete:
root Ethernet SSH exited 255 and the ControlMaster local forward stopped
accepting connections. No AP, netdev, UCI, or hostapd changes were made
in that attempt.

A one-shot guard is at
`tools/t2-root-crossband-ap-guarded.sh` in this worktree. It takes exact root
MAC, boot, channel, stock hostapd hash, ownership, and Ethernet checks;
arms a local watchdog before creating only `wmml1`; and removes only the
two trial BSSes on stop. It leaves the new MLD netdev inert, if created,
because QSDK has rebooted during MLD netdev deletion. The root's runtime
netdevs and trial BSSes are cleared by normal reboot; no persistent AP
configuration is written by the guard.

On resume, relay overlay and root Ethernet SSH were restored. Root and relay
boot IDs, Ethernet carrier/default route, root stock AP state and hostapd
configuration hashes, and relay `wmbhsta0` association were rechecked.
The root-local [20 s baseline trace](evidence/crossband-root/baseline-100ms.json.gz)
received **200/200** replies at 100 ms intervals. The guard was corrected
to validate watchdog delay and detachment before creating trial state, and
to clean up if setup fails. `sh -n` passed. A live invalid-delay dry check
returned `crossband_error=invalid_delay` and left no trial directory.

The guarded root-only trial was started with a 90 s local watchdog while a
30 s root-local [100 ms trace](evidence/crossband-root/pilot-100ms.json.gz)
ran. The guard created `wmml1` on phy2 under `wmmld0`, but the first
`wmml1`/wifi1 MLO BSS did **not** reach `ENABLED` within its 15 s bound:
`crossband_error=link1_bss`. The exit trap removed trial BSSes and marked
the run stopped. `wmml1` remains inert with MAC `0a:03:7f:12:41:41`, MLD
address `02:03:7f:12:dd:d0`, and 5745 MHz/80 MHz; it was intentionally not
deleted because MLD netdev deletion has rebooted this QSDK platform.
`wmml3` is stopped. The root's `wmbh0`, `wmbh1`, `ath1`, and `ath3` stayed
`ENABLED` at their expected frequencies. The trace received **300/300**
fallback replies, and a later root ping received 3/3. Relay `wmbhsta0`
remained associated to root BSSID `02:03:7f:12:dd:df` at 6595 MHz with
`10.98.98.2/30`. No relay MLO association or link fault was attempted.

Root `/tmp/hostapd.txt` identifies the precise ADD failure: `80/80+80 MHz:
no second channel offset`, followed by `Could not set channel for kernel
driver` and `Adding interface bss_config=wmml1 failed`. The trial 5 GHz
`wmml1.conf` had channel 149, operation class 128, and 80 MHz center 155,
but omitted `ht_capab=[HT40+]`. The working stock wifi1 `wmbh1` config
contains that option and hostapd reports `secondary_channel=1`. The guard
generator now adds `ht_capab=[HT40+]` only to the 5 GHz link 1 config. This
corrects the hostapd channel setup failure; a subsequent guarded BSS-only
resume is needed to establish whether QSDK can enable cross-band MLO.

The original guard refuses another start while `wmml1` exists. The retained
netdev must not be deleted on this boot because MLD netdev deletion has
rebooted this QSDK platform.

A separate `tools/t2-root-crossband-bss-resume-guarded.sh` was used for
the exact retained netdevs on this boot. It checks boot ID, ifindices,
MACs, PHYs, MLD owner, prior config hashes and stopped marker, stock APs,
Ethernet management, and the live fallback before starting. It copies the
exact failed configs and inserts `ht_capab=[HT40+]` into link 1 only. Its
local watchdog removes only the two trial hostapd BSSes. It never deletes
or downs MLD netdevs. Shell syntax and three focused render/static tests
passed. A root-local 20-second 100 ms baseline received **200/200** replies.

The BSS-only retry armed a 90-second local watchdog. Hostapd enabled
`wmml1` at 5745 MHz/80 MHz, BSSID `0a:03:7f:12:41:41`, and `wmml3` at
5955 MHz/160 MHz, BSSID `02:03:7f:12:43:44`. The corrected link 1 log
reports secondary channel offset 1 and `AP-ENABLED`; link 3 also reports
`AP-ENABLED`. The 30-second 100 ms fallback trace received **300/300**
replies. The trial was explicitly stopped before its watchdog deadline:
both BSS ADD and REMOVE commands returned `OK`, both trial BSSes became
absent, and both retained VIFs returned to `DOWN`. Root stock APs remained
`ENABLED` on 6595, 5745, and 5955 MHz; root-to-relay post-stop ping was
3/3. Relay `wmbhsta0` remained associated to root `wmbh0` at 6595 MHz
with its sole `10.98.98.2/30`; both boot IDs were unchanged. No relay MLO
association or link fault was attempted.

Raw [baseline](evidence/crossband-root/resume-baseline-100ms.json.gz),
[pilot](evidence/crossband-root/resume-pilot-100ms.json.gz), and
[hostapd excerpt](evidence/crossband-root/resume-hostapd.log.gz)
are retained locally. This establishes that the root can enable a cross-band
MLO AP BSS pair while the disjoint 6595 MHz fallback continues to pass
traffic. Relay association and single-link survival remain unproven.

# Guest-only MLO active-link selection under RF loss

This bounded OpenWrt ARM64 hwsim comparison reused the [matched RF fixture](../../tools/t2-hwsim-rf-link-remove.sh), with identical rx-repair wmediumd (`2eae2328`), upstream testing hostapd 2.11 (`7e5549d1`), OWE/PMF2 two-link association, and 50 ms source-bound service probes. The [trial script](../../tools/t2-hwsim-rf-active-select.sh) selected the carrying frequency from pre-fault payload frames and aborted before RF intervention if it differed from the declared link. Both completed arms suppressed carrying link 0 at 2412 MHz for about ten seconds; link 1 at 5180 MHz remained available. Two treatment candidates and one control candidate selected the wrong carrying link and were retained as pre-fault abort receipts.

The treatment changed only the station's mac80211 debugfs `active_links` from `0x3` to `0x2` after two seconds of suppressed RF. Its `valid_links` remained `0x3`. After restoring RF, the script wrote `0x3` and verified both masks. The AP did not receive a link-removal command or any scheduler change. WPA remained `COMPLETED`; the sole disconnect in each supplicant log was the scripted local teardown after measurement.

| Arm | Baseline | Strict suppressed interval | Common late interval after action | RF restored |
| --- | ---: | ---: | ---: | ---: |
| RF-only control | 59/59 | 35/197 | 24/157 | 196/196 |
| STA active-links selection | 59/59 | 88/196 | 78/156 | 188/197 |

Counts are replies received before each phase end, with 100 ms edge guards. The existing [analyzer](../../tools/t2-hwsim-rf-link-remove-analyze.py) reproduces the table from the [raw guest archive](evidence/hwsim-active-link-selection/raw.tgz); its [summary](evidence/hwsim-active-link-selection/summary.txt) includes p95 RTT. The treatment's worst unanswered run was 3 probe intervals versus 68 in control. The medium logged 212 dropped frames on the suppressed frequency in treatment and 244 in control.

**Outcome:** station-only link selection gave partial service improvement, but still delivered only 78/156 replies in the common late window. It does not establish a working native survivor. The guest AP MLD exposes no `active_links` debugfs control, so this experiment cannot change its downlink scheduler. The station mask could be restored without reassociation and post-test source-bound ping passed 3/3, but the immediate restored phase was 188/197. This debugfs control is a guest diagnostic, not a supported production interface. The used upstream hostapd code explicitly clears advertised TID-to-link negotiation support in `src/ap/ieee802_11_eht.c`, so this binary cannot exercise standards-negotiated TID mapping.

The [cleanup receipt](evidence/hwsim-active-link-selection/guest-after.txt) confirms removal of namespaces, hwsim module, RF marker, trial files and staged executables. No physical router was touched.

## Advertised TID mapping capability

The running guest's upstream hostapd 2.11 source clears the AP MLD TID-to-link negotiation capability, and its `nl80211_copy.h` has no `NL80211_CMD_ADV_TTLM_REQUEST` or `NL80211_EXT_FEATURE_AP_ADV_TTLM`. The guest `iw` exposes per-TID aggregation/rate settings but no TID-to-link map command. The current hwsim driver source also has no AP advertised-TTLM implementation. Thus there is no standards-advertised AP mapping path to compare on this guest.

OpenWrt's later [advertised TTLM patch](https://git.openwrt.org/openwrt/openwrt/tree/package/network/services/hostapd/patches/609-AP-MLD-advertise-a-TID-to-link-mapping.patch) requires its preceding critical-update patch and mac80211 support for the new nl80211 request and `AP_ADV_TTLM` feature. The driver must time the switch, disable links outside the map, count its duration, and report lifecycle events; hostapd gates the request on those advertised driver capabilities. Copying only a newer hostapd binary into this older guest would not provide that kernel/driver contract.

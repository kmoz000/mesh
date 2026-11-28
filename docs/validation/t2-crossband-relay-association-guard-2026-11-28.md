# Disjoint cross-band MLO association guard: local validation only

The root-only AP BSS trial enabled MLO at 5745 MHz on wifi1/phy2 and 5955 MHz on wifi3/phy4 while the platform 6595 MHz fallback on wifi2/phy3 passed 300/300 probes. This record prepares a relay association-only trial. It does not report a relay association or a fault pass.

## Address ownership constraint

The live relay has `10.98.98.2/30` solely on platform-owned `wmbhsta0`, and its UCI config enables MLO route handoff. A successful MLO join with that route handoff enabled could move the address to `wmbhmld0`. The earlier cleanup watcher assumed the address stayed on `wmbhsta0`; it could then refuse to certify fallback after rollback. The revised `tools/t2-relay-crossband-cleanup-guard.sh` makes the first trial association-only: under the existing candidate12 file/timer/boot snapshot, activation changes only the MLO radio list to `wifi1,wifi3`, the frequency list to `5745,5955`, and removes `backhaul_route_addr`. It restarts the daemon and immediately verifies the original 6595 MHz fallback still carries the sole `/30` and reaches the root. The snapshot rollback restores original UCI and daemon files. No MLO address, route, client forwarding, or link fault is exercised by this trial.

The watcher requires independent relay `eth0` SSH from the root, the exact current boot/MLD identity, no existing trial links, an armed candidate12 rollback guard, and the unchanged baseline UCI. Cleanup stops the trial daemon, removes only previously absent `wmbhml0` and `wmbhml1` after checking their MLD/PHY identity, and invokes the candidate12 rollback. It retains `wmbhmld0` because QSDK has rebooted during MLD parent deletion. A foreign link identity is quarantined before service stop. If a trial link cannot be removed, the original daemon/config is still restored and the trial is quarantined for operator review. The guard cannot guarantee atomicity against an unrelated process changing address ownership at the same instant.

Seven local mocks pass, covering cleanup order, foreign link refusal, absent links, route handoff disabling before restart, changed baseline refusal, a failed `iw` deletion, and supplicant auto-deletion. Shell syntax passes. These mocks do not validate QSDK behavior or the detached watchdog in OpenWrt.

## Current root AP blocker

After the earlier wired guard's QSDK network reload, root `wmmld0` remained at ifindex 37/MAC `02:03:7f:12:dd:d0`, but `wmml1`, `wmml2`, and `wmml3` are all absent. The parent also has no bridge master. The existing first-window root cross-band guard requires `wmml2` and `wmml3`; its resume guard requires retained `wmml1` and `wmml3`. Neither may safely arm against this current state. A new root guard must verify the present parent and stock APs, create only `wmml1` and `wmml3`, start both BSSes, and restore BSS/bridge state under a router-local watchdog without deleting the MLD parent. Its cleanup must be validated before a relay association attempt.

The relay script remains **local-only** until that root guard and an OpenWrt watchdog/rollback rehearsal pass. No router was mutated while preparing this record.

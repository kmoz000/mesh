# Distinct 6 GHz client on the existing 160 MHz AP: negative admission result

The two T2 routers kept their production 6595 MHz / 160 MHz settings. This
bounded trial temporarily replaced the relay's daemon-owned station with an
independently addressed, ordinary managed station (`csta6`,
`06:03:7f:12:1b:1b`) on the already operating root AP
(`02:03:7f:12:dd:df`). The root exposed only a temporary, source-scoped
`198.18.96.1/30` service. Both routers had independent wired management and
local restore guards. No client throughput measurement was made.

The first private join helper omitted the production backhaul's per-interface
`SET sae_pwe 2`. It created `csta6` with a new ifindex and the exact distinct
MAC but did not complete SAE within 20 seconds. Root's independent one-second
observer saw no candidate station row. The original backhaul later restored;
the old guard's active marker remained after its watcher logged restoration,
so an explicit identity-bound `guard restore` cleared that marker after
verifying the original source-bound service. The stale marker state was
archived locally before resetting only this trial's markers.

One corrected countertest used the exact [private helper](../../tools/t2-client6-private-join/main.go)
and [guard](../../tools/t2-client6-private-join/guard.sh). The helper's
read-only `GET sae_pwe` on the newly adopted private interface returned `0`.
It set that **private interface** to production mode `2` and verified
`GET sae_pwe=2` before adding the SAE profile. Nonsecret supplicant status
samples showed `SCANNING` at sample 0, `ASSOCIATING` at samples 1–12,
`DISCONNECTED` at sample 13, then `ASSOCIATING` at samples 14–19. It did not
reach `COMPLETED` within the declared 20-second window. Root again saw no
candidate station row over 80 one-second readbacks; no `.96` data or private
route was admitted. This establishes that missing H2E was real but was **not
sufficient** to explain the failed independent association. The available
traces do not identify a lower-level SAE or driver rejection reason.

The corrected helper's ARM64 SHA-256 was
`54d6e892298c8123ddf86a70df1fff1a2be2eb11187cf2b7bbb00969f3217e4e`.
The exact guard script SHA-256 was
`6049e8cfb35f2c81a15f3e78ddd50952c87a7a9dd0661fb3ec702732d6ec027c`.
No credential value was printed, written to an argument, or included in this
evidence. The helper derived the enrolled SAE password in process memory from
the relay's existing private network key.

The [final relay readback](evidence/t2-client6-private-h2e-2026-11-30/relay-final.txt)
at uptime 353621.33 confirms the original daemon station on phy3 at
6595 MHz / 160 MHz, original MAC, WPA SAE `COMPLETED`, source-bound
`10.98.98.2`→`10.98.98.1` ping 2/2, wired carrier 1, private `csta6`
absent, and guard active marker absent. Root independently confirmed the
original peer `AUTHORIZED` with PMF, reciprocal source-bound ping 2/2, and
all temporary `.96` address, rules, and listeners absent. The guard restored
the original service itself in the corrected trial; no watchdog remained
active after cleanup.

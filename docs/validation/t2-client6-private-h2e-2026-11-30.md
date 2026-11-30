# T2 client role on the existing 6 GHz / 160 MHz AP

The two T2 routers kept their production 6595 MHz / 160 MHz settings. This
early bounded trial temporarily replaced the relay's daemon-owned station with an
independently addressed, ordinary managed station (`csta6`,
`06:03:7f:12:1b:1b`) on the already operating root AP
(`02:03:7f:12:dd:df`). The root exposed only a temporary, source-scoped
`198.18.96.1/30` service. Both routers had independent wired management and
local restore guards. No client throughput measurement was made in that early
trial.

The first private join helper omitted the production backhaul's per-interface
`SET sae_pwe 2`. It created `csta6` with a new ifindex and the exact distinct
MAC but did not complete SAE within 20 seconds. Root's independent one-second
observer saw no candidate station row. The original backhaul later restored;
the old guard's active marker remained after its watcher logged restoration,
so an explicit identity-bound `guard restore` cleared that marker after
verifying the original source-bound service. The stale marker state was
archived locally before resetting only this trial's markers.

One corrected countertest used the helper and guard preserved in commit
`082025c`. The helper's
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

## Native create-time MAC check

The corrected attempt's retained [relay kernel log](evidence/t2-client6-private-h2e-2026-11-30/relay-kernel-trial.txt)
shows `VDEV Create 00:03:7f:12:1b:1b` for `csta6` at uptime 353531.233,
although the guard later changed the Linux netdev MAC to
`06:03:7f:12:1b:1b`. Three connect starts ended with external-auth timer
expiry. Root's hostapd log had no candidate-MAC entry during the parked
interval. These observations made the post-creation Linux MAC change an
insufficient identity proof.

One subsequent bounded check used QSDK's documented `wlanconfig ... wlanmode sta
wlanaddr 06:03:7f:12:1b:1b` create-time option. The revised guard required
the newest kernel `VDEV Create` receipt and the Linux netdev MAC both to show
the distinct address before deriving the SAE credential or joining. The
command returned, but `/sys/class/net/csta6/ifindex` was absent immediately.
The guard stopped there and restored the original station. There was **no
new client association attempt** in this check. The focused
[kernel excerpt](evidence/t2-client6-private-h2e-2026-11-30/relay-native-kernel.txt)
contains no candidate VDEV creation receipt; it does show original-address
VDEV creation during the local service transition. It does not establish why
the QSDK command produced no `csta6` netdev, so this is a failed admission
gate, not a driver error-code diagnosis.

The [native-check readback](evidence/t2-client6-private-h2e-2026-11-30/relay-native-final.txt)
at uptime 354292.94 confirms the original SAE station at 6595/160,
source-bound ping 2/2, csta6 absent, guard active marker absent, and wired
carrier 1. Root independently confirmed its original peer AUTHORIZED with
PMF, reciprocal ping 2/2, and private endpoint removal. The revised guard
SHA-256 was `69d49b978546390954d73854a7157b18652f5cf5de4e4b096f65d32bb435c1f2`.

## Driver-discovered T2 client role

A subsequent guard used the driver's own VIF allocation and never changed
the Linux MAC. It required a fresh `csta6` ifindex, matching firmware VDEV
and netdev MAC among two enrolled lab identities, the old mesh station and
daemon absent, ordinary three-address mode (`get_wds=0`), exact SAE/PMF
association, and a private `198.18.96.2/30` route. Root independently
required the old station's deauthorization followed by a fresh protected
authorization. This is a temporary client role on the **same T2 radio**, not
a separate client device or concurrent mesh and client service.

The first factory-intent check produced firmware `csta6` address
`06:03:7f:12:1b:1b`; its guard expected the permanent `00:` address and
stopped before SAE. A same-boot [clock marker](evidence/t2-client6-private-h2e-2026-11-30/relay-factory-clock.txt)
showed kernel log timestamps lagged `/proc/uptime` by about 4.60 seconds.
This places the [new `csta6` VDEV creation](evidence/t2-client6-private-h2e-2026-11-30/relay-factory-kernel.txt)
about 3.65 seconds after the guard's old-station-absent marker, consistent
with its three-second pause. The result did not justify inferring another
actor or an AP rejection. The
[factory-check final receipt](evidence/t2-client6-private-h2e-2026-11-30/relay-factory-final.txt)
shows normal restoration.

One final driver-discovered trial admitted the VIF with the permanent
`00:03:7f:12:1b:1b` address on both firmware and Linux, new ifindex 333.
The private interface read `sae_pwe=0`, then verified production H2E mode
`2`; SAE reached `COMPLETED` on the exact root BSSID at 6595 MHz by its
second one-second status sample. The
[relay during-state](evidence/t2-client6-private-h2e-2026-11-30/relay-role-during.txt)
shows `csta6` on 6595/160 with WDS off, the original VIF and daemon absent,
and `.96.2` routed only over `csta6`. Root observed old deauthorization,
fresh authorization with PMF, private source traffic and return service.
The eight-stream receiver measured **1.2556 Gbit/s upload** and
**1.7859 Gbit/s download**; loaded RTT p95 was 4.39 and 8.224 ms. The
private client was explicitly removed, and the original mesh station
rejoined before the next experiment.

## Bilateral RX packet steering A/B/A

A fresh protected client-role association used the same proven admission
path. Root and relay's four data-VAP RX queues began at `rps_cpus=0` and
`rps_flow_cnt=0`, with CPUs 0–3 online. The middle phase set all four queues
on both VAPs to mask `b` (CPUs 0, 1, and 3), with exact readback and local
timed restoration. Each A1, B, A2 phase used eight TCP streams in each
direction for eight seconds, with a concurrent source-bound 10 Hz RTT probe.

| Phase | RX masks | Upload receiver | Download receiver | Loaded RTT p95 up/down |
| --- | --- | ---: | ---: | ---: |
| A1 | `0` | 1.2425 Gbit/s | 1.7686 Gbit/s | 3.513 / 5.757 ms |
| B | `b` | 2.2324 Gbit/s | 2.4675 Gbit/s | 16.614 / 19.858 ms |
| A2 | `0` | 1.2719 Gbit/s | 1.6890 Gbit/s | 3.881 / 5.397 ms |

B exceeded the predeclared **2.00 Gbit/s** goodput target in both directions,
but failed the **loaded p95 ≤10 ms** latency gate. It is a throughput
diagnostic, not a qualified automatic default. A1 upload returned 82/82
probes and download 81/81; B returned 81/81 in each direction; A2 returned
82/82 upload and 81/81 download. No RTT sample was missing in the common
windows. The paired root campaign receipt is commit `cc204f7`.

The relay RPS guard used [this exact script](../../tools/t2-client6-private-join/rps-guard.sh),
SHA-256 `1248f712e4d62bc125767a34bc90180358721bf3add36d479aba47115e1629ce`.
The 210-second role guard was
[the current fixture](../../tools/t2-client6-private-join/guard.sh),
SHA-256 `ef5013043c9b125f1a6519cc4ae4536ce4854f616a3decf8d03b624c1c91cc55`;
its ARM64 private helper SHA-256 was
`83633d8bee7a515ff407e3dfcc0394b22bbddbcff877cdf018cc41dd4b72ab0c`.
The [final relay receipt](evidence/t2-client6-private-h2e-2026-11-30/relay-rps-final.txt)
at uptime 355323.72 shows both guards restored, `csta6` absent, the
original SAE mesh station at 6595/160, four original RX masks `0`, wired
carrier 1, and source-bound ping 2/2. Root independently verified its
original protected peer, four RX masks `0`, return ping 2/2 and private
endpoint removal. Both temporary guard stages were removed.

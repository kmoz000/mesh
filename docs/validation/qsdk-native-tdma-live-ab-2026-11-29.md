# QSDK native TDMA guarded A/B attempt, 2026-11-29

The two T2 devices ran the same production wireless configuration. The root
was `10.255.255.38`, the relay `10.255.255.39`. This was a live, bounded
experiment; no scheduler setting was persisted.

## Native contract and preflight

On the root, `/lib/wifi/qcawificfg80211.sh` had SHA256
`ed277b1b5e5738dfa4329792d25ce3aeb8be5579e14c57192cae2efc3f759295`.
Its `tdma_radio_configcfg80211()` reads the `wireless.<device>.tdma` UCI value
and writes it verbatim to `/sys/kernel/debug/tdma_radio/<device>/cfg`:

```sh
config_get tdma $device tdma
if [ -n "$tdma" ]; then
    echo "$tdma" > /sys/kernel/debug/tdma_radio/$device/cfg
fi
```

Root UCI and driver readback both reported `1 0 5000 10 0 10`; root wireless
file SHA256 was `53593a5d33a830071814cf89d15f11295a070859ed1a4b5f39738a77554289bf`.
The active backhaul AP was `wmbh0`, with one associated TDMA peer
`00:03:7f:12:1b:1b` and 160 MHz width. Width was discovered live. Root
overlay interface `wantastic0` was a TUN, and its default underlay route was
`192.168.24.1 dev eth0`; `eth0` was `UP,LOWER_UP`. No updater process was
active, and the next root hourly check was expected around 04:49:35 UTC.

The guard staged in `/tmp` on root used BusyBox `start-stop-daemon -S -b -m`
with a PID file to detach its watchdog. A read-only daemon smoke test survived
SSH exit: PID and ready marker were both `27384`, and the delayed completion
marker appeared. Local fake-QSDK tests passed for manual restore, watchdog
restore on association loss, and failed write rollback.

## A1 enabled baseline and stopped transition

At ~04:35 UTC, two simultaneous 20-second source-bound TCP iperf3 runs with
four streams each measured:

| Direction | Sender | Receiver | TCP retransmits |
| --- | ---: | ---: | ---: |
| root `10.98.98.1` → relay `10.98.98.2` | 170.6 Mb/s | 168.4 Mb/s | 0 |
| relay `10.98.98.2` → root `10.98.98.1` | 1159.6 Mb/s | 1154.3 Mb/s | 0 |

Raw iperf3 JSON was retained locally during the run as
`build/tdma-ab-artifacts-20261129/tdma-A1-38.json` (SHA256 `3f8f1a73173adf61a0e5f58afe138cea034cc16a8f4c0fe7189bea1af57c095e`)
and `build/tdma-ab-artifacts-20261129/tdma-A1-39.json` (SHA256
`3dcb7d46901e58af06979c73258370db03b3cccd3ada0bec976d84ed458ea53a`).
This host build directory is Git-ignored. The raw guard state, including its
`ready`, `restored`, `original`, `off`, PID and ready marker, is copied there as
`wmesh-tdma-trial0429/`. The postchecks are `post-38.txt` (SHA256
`b90c098927cf41267938b66e8190381f15c9f7c1bacb56287297d09d237e612f`)
and `post-39.txt` (SHA256
`eb5abb86c4674cad53825a3ac038fe773b5171c18bad0ce601688480f7ceaa4a`).
The native write error was captured in the command output quoted below; the
guard watchdog made no log file because BusyBox `start-stop-daemon` detached
it with standard output closed.

At 04:36:40 UTC, the root guard armed a 180-second local watchdog and tried
to write only `0 0 5000 10 0 10` to the native `cfg` file. The driver
returned `tee: /sys/kernel/debug/tdma_radio/wifi2/cfg: I/O error`. The guard
failed before declaring an off state, ran its exit restore, and created its
`restored` marker. Driver and UCI readback remained exactly
`1 0 5000 10 0 10`. No B run was made, and no second write was attempted.

Independent monitoring through 04:37:39 UTC found 1650/1650 answered
source-bound 100 ms probes in each direction, and 420/420 answered overlay
probes in each direction. Root AP and relay station remained associated;
boot IDs, running agent PIDs and candidate hashes were unchanged. Read-only
`dmesg` showed no TDMA-specific diagnostic for the EIO.

This result demonstrates strong directional asymmetry under the enabled
scheduler. It does **not** isolate TDMA as the cause. The native debugfs
writer's presence is not proof that this QSDK build supports live switching
while the radio is up. Investigate the driver write handler or vendor support
before considering another live scheduler experiment. Do not infer a 320 MHz
configuration or an off-state performance result from this attempt.

## Read-only control-path audit

After the stopped trial, a read-only search of `/lib/wifi`, `/etc/init.d`,
`/etc/config`, and `/usr/lib` on the root found only the vendor `cfg` writer
above for native QSDK TDMA. The only TDMA debugfs paths were
`/sys/kernel/debug/tdma_radio/wifi[0-3]` (each with `cfg`, `stats`, `group`,
`entry`) and an empty `tdma_sta` directory. `group` and `entry` were write-only
and had no documented readback here. `umac.ko` contained the symbols
`tdma_radio_set_cfg` and `ieee80211_parse_tdma_config`, but no source or
diagnostic explaining the EIO was present on device. The separate
`/etc/init.d/wmeshd` TDMA option controls the project's nl80211 airtime
weights, not this QSDK scheduler.

Treat runtime native TDMA switching as unsupported on this firmware until
the driver handler or vendor documents a valid live sequence. Keep the
existing startup UCI value; do not attempt to work around EIO by restarting
the radio under this trial plan.

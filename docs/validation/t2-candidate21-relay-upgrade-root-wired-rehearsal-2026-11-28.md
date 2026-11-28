# Candidate21 relay upgrade and root wired guard rehearsal

Date: 2026-11-28 UTC. This record covers one relay baseline upgrade and one
root-only, no-client wired guard rehearsal. No cable, client, or backhaul link
fault was applied. The relay wired guard was not rehearsed.

## Relay candidate21 baseline upgrade

The relay was reached through independent `eth0` SSH from the root. Its
candidate20 binary was `e218a79741b8792fbc3297add26e3f5dd4601759fc5d43332e939630645a80d3`.
The release archive supplied candidate21 binary
`699a033b2d48ae82d8534aa7fa271318a1b410e9e7643211c624935eaa86c73c`
and service payload
`a3f0ce8e57ea63b843c9f94b72d7e7f8a5389354008509550e8b0486c96e35f1`.
The staged binary passed `selftest` and both staged hashes matched the archive.

The existing candidate12 timer and boot rollback took a file snapshot and
armed for 900 seconds. The binary was installed and validated by its guarded
installer, then the service payload was atomically replaced and restarted
under the same guard. The custom `/etc/config/wmesh` hash remained
`c35691bb8442673e24993cf094a201d13df31c2f8dac2ae2106518431fe37711`.
The relay's live executable matched candidate21, `selected_path` remained
`single`, `wmbhsta0` stayed associated at 6595 MHz, and exactly one
`10.98.98.2/30` remained on that interface. The default route stayed on
`eth0`; no MLO link VIFs were present. The root's independent SSH and 6 GHz
ping succeeded. A 100 ms baseline probe sent and received 200/200 requests;
the 90-second upgrade-window probe sent and received 900/900. The file and
boot guard was then committed and disarmed.

## Root wired guard rehearsal

Both routers passed preflight for the VM-tested v2 wired guard: candidate21
binary, `eth0` carrier and default route, isolated and DOWN `eth1` (ifindex
4), no `wmbhsta1`, no pending UCI changes, and no `10.99.99.*` address. The
exact v2 guard and boot helper were staged on both routers. Only the root
`rehearse` action was run. It armed a 60-second local timer and boot guard,
then called its rollback without changing any trial configuration.

The rollback called `/etc/init.d/network reload`, which caused QSDK Wi-Fi
reinitialization despite the absence of trial changes. Console output
included driver `-22` errors, `/sbin/wifi` warnings, missing `ath*` devices
during reload, and an `udhcpc` lease failure. The 120-second 100 ms probe
recorded **791/1200 received, 409 lost (34.1%)**, with its longest gap at
sequences 178–576: **399 consecutive missing replies, about 39.9 seconds**.
The raw trace is at
[the captured probe archive](evidence/relay-c21-upgrade/root-probes.tar.gz).

The rehearsal reported `rollback_role=root` and `rehearsal_passed=yes`; the
guard's `rolled-back` marker exists and its timer and boot markers are gone.
Both boot IDs were unchanged. Root `wmbh0` recovered ENABLED at 6595 MHz and
back in `br-lan`; `wmbh1` recovered ENABLED at 5745 MHz. The root retained
`10.98.98.1/30` on `br-lan`, and both default routes remained on `eth0`.
Relay `wmbhsta0` recovered COMPLETED at 6595 MHz with its sole
`10.98.98.2/30`. A separate post-recovery 100 ms probe passed 200/200.
The root's previously retained, inert cross-band `wmml1` and `wmml3` VIFs
were cleared by the Wi-Fi reload; the MLD parent `wmmld0` remains.

The v2 no-client rehearsal is therefore **disruptive on this QSDK hardware**
and cannot qualify the wired client/failover gate. Do not run the relay
rehearsal or a physical wired fault with this guard until the no-change
rollback path is corrected and a new guard passes local and device checks.
Raw probe JSONs and their SHA-256 digests are saved under
[the review evidence](evidence/relay-c21-upgrade/).

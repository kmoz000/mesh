# Unpinned parent admission in a disposable OpenWrt guest

The leaf first joined relay A while root C's AP did not exist. Its original
`wmesh-bh` network 0 showed `bssid=any` in `LIST_NETWORKS`, while
`GET_NETWORK 0 bssid` returned `FAIL`. The leaf's source-bound ping reached
relay A, and after root C was introduced it reached root C through A. The
six-radio mac80211_hwsim fixture used stock hostapd WPA3-SAE and the normal
three-node controller/agent process path. No physical router was changed.

| Binary and treatment | Parent result | Final leaf association |
| --- | --- | --- |
| Stock `a21054e6` binary `b9cc897cf275...`, no fault | No `parent-trial` queued in 90 seconds | Old relay `42:00:00:00:03:00`; original network 0 still `any [CURRENT]` |
| Patched binary `ccd61f93910f...`, no fault | Trial 1 queued and reconciled `outcome=2` in 5.52 seconds | Root `42:00:00:00:00:00`; original network 0 remained `any [DISABLED]`, temporary pinned network 1 was current |
| Same patch, root candidate ingress echo fault only | Trial 1 queued and reconciled `outcome=3` in 8.57 seconds | Old relay `42:00:00:00:03:00`; original network 0 `any [CURRENT]`, `GET_NETWORK 0 bssid=FAIL`; post-rollback source-bound root ping 5/5 |

The fault was installed after old-path reachability passed. The root's old
relay WDS ingress port marked matching leaf echo requests; only candidate
requests arriving without that mark were dropped. The pretrial drop counter
was zero. Thus the rollback arm tested a candidate-only service failure while
the original path remained usable.

## Stronger candidate with a measured client scan

The first power-only attempt did not produce a signal gap. The follow-up
used the existing hwsim wmediumd SNR matrix: root C → leaf B 35 dB and
relay A → leaf B 15 dB. The leaf first associated with relay A while C's
AP did not exist. Once C appeared, a direct nl80211 scan on that same leaf
station showed C at **−56 dBm** and A at **−76 dBm**, a 20 dB gap. The
source was still associated to A. The candidate-only ingress fault was
then armed with a zero drop counter before starting the controller.

| Binary | Trial result | Leaf association and service after trial |
| --- | --- | --- |
| Earlier patch `ccd61f93910f...` | Trial 1 queued; leaf transaction rejected; no reconciliation in 90 seconds | **Wrong:** `iw link` and `STATUS` showed failed root C `42:00:00:00:00:00` even though original network 0 said `any [CURRENT]` and temporary pinned root network 1 was disabled. Source-bound ping 0/5; root fault counter dropped six requests. |
| Exact-BSSID return patch `535093aad74d...` (`ca621d0`) | Trial 1 reconciled `outcome=3` in 6.56 seconds | Old relay A `42:00:00:00:03:00`; original network 0 remained `any [CURRENT]` and `GET_NETWORK 0 bssid` returned `FAIL`. Source-bound ping 5/5, 0% loss. |

The same matrix, key, BSSID identities, candidate-only fault, and guest
scripts were used for both arms. These receipts establish the old wildcard
rollback failure and the corrected exact-BSSID return in this guest; they
do not establish radio performance on physical devices.

## Reproduce

Boot the repository's existing vlab guest on port 2222. Run
`tools/vlab/parent-unpinned-admission.py BINARY stock|patched|fault OUT.json`
for the original three arms. For the measured stronger-candidate pair, run
`tools/vlab/parent-unpinned-admission.py BINARY strong-fault OUT.json WMEDIUMD_ARM64`
once with each binary. The tested static ARM64 wmediumd SHA-256 was
`d8ba811f16b262d8c1ca5e0efde54b334cd4c932f07d222078fd78c0f8114fb1`.
The runner installs the exact two guest scripts alongside the binary, records
the controller and leaf logs/readbacks, and runs `lab down` in a `finally`
block. The stronger arm refuses to proceed without both BSSIDs in the leaf's
scan and a measured signal gap of at least 15 dB.

The five completed raw receipts and one aborted setup receipt are in
`evidence/parent-unpinned-admission-2026-11-30/*.json.gz`. The first two
receipts predate the runner's later extra `leaf_root_ping` field; their
setup output itself records `STAGE_leaf_reach` and the returned wait time.
All three runs finished with the lab down before the next run. The aborted
stronger arm required terminating its unresponsive disposable QEMU guest.
The two measured stronger arms each ran `lab down` and left `/lab/phys`
absent.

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

The stronger-candidate variant lowered only the simulated relay AP's
transmit power and required an actual leaf scan with root RSSI at least
15 dB stronger before starting the controller. Its first attempt made the
guest stop answering SSH at the banner stage. After a disposable guest
restart, the bounded retry reached the scan gate but exited before
`SCAN_ROOT_STRONGER`, before the candidate fault, and before a controller
trial. The leaf was still on the old relay at −50 dBm. The scan's exact
two-RSSI values were not captured, so this is a failed setup rather than a
measured stronger-candidate rollback. Both attempts were torn down; the
second abort receipt is archived. **No stronger-candidate rollback claim**
is made.

## Reproduce

Boot the repository's existing vlab guest on port 2222. Run
`tools/vlab/parent-unpinned-admission.py BINARY stock|patched|fault|strong-fault OUT.json`
for each arm, with the stock and patched ARM64 executables supplied explicitly.
The runner installs the exact two guest scripts alongside the binary, records
the controller and leaf logs/readbacks, and runs `lab down` in a `finally`
block. The stronger arm refuses to proceed without both BSSIDs in the leaf's
scan and a measured signal gap of at least 15 dB.

The three completed raw receipts and one aborted setup receipt are in
`evidence/parent-unpinned-admission-2026-11-30/*.json.gz`. The first two
receipts predate the runner's later extra `leaf_root_ping` field; their
setup output itself records `STAGE_leaf_reach` and the returned wait time.
All three runs finished with the lab down before the next run. The aborted
stronger arm required terminating its unresponsive disposable QEMU guest.
The bounded retry ran `lab down` and left `/lab/phys` absent.

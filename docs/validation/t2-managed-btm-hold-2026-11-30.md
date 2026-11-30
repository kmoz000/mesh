# QSDK station retention and transition controls

## Published alpha.5 control

Both T2s used the executable extracted from the published v0.2.0-alpha.5 Linux ARM64 archive. Its binary SHA-256 was `9ecb9e41c4730d2d803de84ccf311f7fb929376e10685371cfca9480bff16c84`.

The root requested A to B while the station had SAE, required PMF and source TCP service. The station's managed-roam command reported that its disconnect request was refused and its profile check failed during the transition. B registered no SAE authentication, EAPOL or TCP. The root kernel observed a client disassociation with reason 8 on A and freed the station. A reauthorized it 1.22 s later. It remained continuously authorized on A for 63.68 s until an explicit direct station disconnect/reconnect control.

The root's two private BSSes both reported initial inactivity 30 s, authentication inactivity 180 s and associated inactivity 300 s. This same-source re-entry did not produce an automatic 30 s disconnection. The test cannot establish the cause of the earlier unrequested cross-BSSID move. Logging was limited to the disposable APs; root stock debug mask, stock channel and backhaul checks passed at teardown.

[Root event timings, QSDK inactivity settings and cleanup](evidence/t2-managed-btm-hold/control.txt)

## Patched client with measured target dwell

The relay used the control-socket fix with SHA-256 `870148491751836e3e1fd1bb08bfc7d9d015df53350d97d9f16f2bfca74dbd05`. The root used the published alpha.5 executable. The same client received three protected invitations and completed all three. Each target authorized the station with SAE and required PMF, and answered the client TCP probes.

| Request | Previous target dwell before invitation | Destination absence before returning | Request to target authorized | Gap between matched TCP responses |
|---|---:|---:|---:|---:|
| A → B | Initial association | First visit | 0.81 s | 1.212 s |
| B → A | 26.10 s | 28.11 s | 1.29 s | 1.763 s |
| A → B | 40.17 s | 42.66 s | 1.28 s | 1.760 s |

After the third move, the unpinned station remained authorized on B for at least 64.52 seconds. Root QSDK diagnostics recorded the client's disassociation reason 8 and release of the source peer on each requested move. At all 195 paired, approximately one-second samples, the firmware station table showed at most one of these two BSSes carrying the client. The root's header-only observers matched 1,367 TCP SYN and SYN-ACK pairs across the campaign. The three changes of forwarding port all corresponded to explicit invitations.

Both the return below the 30 s initial-inactivity setting and the return above it worked. The direction also changed, and the test used one same-radio BSSID pair on one root. The earlier unrequested return did not recur, so this campaign cannot establish its cause, a universal cooldown or cross-node reliability. A fourth move was withheld to preserve the station's independent cleanup deadline.

The root test APs, private keys, executable stage and bridge were removed. The stock debug mask, management route, backhaul probe, channel, boot ID and persistent wireless configuration were verified after cleanup.

[AP events, QSDK kernel receipts, TCP gaps and cleanup](evidence/t2-managed-btm-hold/patched-events.txt) · [Per-BSS QSDK station presence and idle samples](evidence/t2-managed-btm-hold/patched-qsdk-peer-table.txt) · [Matched TCP responses by AP and client port](evidence/t2-managed-btm-hold/patched-tcp-ports.txt)

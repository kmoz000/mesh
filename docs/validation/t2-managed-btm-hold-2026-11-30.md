# QSDK station retention and transition controls

## Published alpha.5 control

Both T2s used the executable extracted from the published v0.2.0-alpha.5 Linux ARM64 archive. Its binary SHA-256 was `9ecb9e41c4730d2d803de84ccf311f7fb929376e10685371cfca9480bff16c84`.

The root requested A to B while the station had SAE, required PMF and source TCP service. The station's managed-roam command reported that its disconnect request was refused and its profile check failed during the transition. B registered no SAE authentication, EAPOL or TCP. The root kernel observed a client disassociation with reason 8 on A and freed the station. A reauthorized it 1.22 s later. It remained continuously authorized on A for 63.68 s until an explicit direct station disconnect/reconnect control.

The root's two private BSSes both reported initial inactivity 30 s, authentication inactivity 180 s and associated inactivity 300 s. This same-source re-entry did not produce an automatic 30 s disconnection. The test cannot establish the cause of the earlier unrequested cross-BSSID move. Logging was limited to the disposable APs; root stock debug mask, stock channel and backhaul checks passed at teardown.

[Root event timings, QSDK inactivity settings and cleanup](evidence/t2-managed-btm-hold/control.txt)

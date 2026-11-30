# Protected SAE progress guard: second T2 window

The isolated 2.4 GHz pair ran on one root chassis, BSSID A
`06:03:7f:12:15:15` and B `0a:03:7f:12:15:15`, at 2417 MHz.
The relay was a distinct, three-address managed station with SAE and PMF
required. This is a same-chassis BSSID handoff, not cross-node roaming.
Both radios retained independent 6 GHz management and local rollback guards.

The station initially joined B. Before any invitation, 20/20 source-bound
TCP connections from `198.18.88.2` to `198.18.88.1:5201` succeeded
(`pre.csv`). The long-running probe was accidentally started with count 1800,
which the probe rejected as `invalid source or timing` (`probe.err`). It
produced no continuous TCP samples. Accordingly, this window cannot support
an outage-duration or delivered-TCP comparison.

1. With the progress option **off**, root invited B→A at root uptime
   340341.47. The private supplicant accepted status 0 at UTC
   1796026757.276263 and reported A connected at 1796026757.681209.
   The command reported target authorization with unpinned policy (`go1.out`).
   The first AP fixture later reached its independent lifetime and removed
   the station; this is not an unsolicited roam result.
2. A fresh AP fixture used the same BSSIDs and credentials. Its first B→A
   invitation at uptime 340424.51 received supplicant BTM response status 7;
   the target did not switch (`go2.out`, `events.safe`). The target was absent
   from the station's fresh scan cache. Both BSSIDs were then explicitly
   observed in scan results before the next invitation.
3. With `-native-sae-progress-experimental` **on**, root invited B→A at
   uptime 340471.62. The supplicant selected A and sent BTM response status 0
   at UTC 1796026886.326530. The candidate command returned
   `target authentication neither completed nor demonstrably stalled`
   (`go3.out`); it made no recovery mutation. The client later disconnected
   from A at 1796026890.566295 and reconnected to B at 1796026890.978843.
   There was no proven A authorization or delivered TCP on A in this move.

The option entered its progress guard but did not prove a faster protected
handoff. Keep it out of the release build. The first-window control is an
association witness, while the failed continuous probe prevents an
attributable service-gap comparison in this second window.

After the station was removed, the second root AP fixture reported
`restored=stock,backhaul,bridge,prefix`. Root private AP/bridge interfaces
were absent. The relay local guard reported `restored freq=2462 width=20`;
the private station was absent and the original `wmbhsta0` 6 GHz route was
connected. Root and relay temporary credential files and stages were removed.
`root2-*.log` and `events.safe` contain only operational events; the private
supplicant debug log and SAE key were not archived.

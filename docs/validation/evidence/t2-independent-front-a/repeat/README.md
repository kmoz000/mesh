# Repeat of the protected T2 parent-A forwarding check

On 2026-11-30 the same physical cohosted leaf again joined front A and exchanged two successful round trips from its isolated endpoint to the root. The independently initiated return test sent two ICMP requests from the root and received **one reply**. The coordinator required both replies and withheld the move to B.

| Source and destination | Result |
|---|---|
| Leaf 198.18.56.2 → root 198.18.56.1 through A | 2/2 replies |
| Root 198.18.56.1 → leaf 198.18.56.2 through A | 1/2 replies |
| Separate upstream A and B reverse tests before leaf join | 2/2 replies on each |
| Independent 6 GHz backhaul | 122/122 replies; mean RTT 2.488 ms |

The .38 front bridge learned the new leaf endpoint MAC on its expected protected WDS port. Independent passive snapshots on .39 also showed the exact endpoint MAC, 02:6a:ba:2f:f6:82, dynamically learned on the expected 2.4 GHz root WDS child ath5.sta1. The root endpoint neighbor entry carried that same MAC and transitioned from DELAY to PROBE. Both stock APs remained enabled without clients during the snapshots. The packet count identifies the unmet service requirement. The available observations cannot locate the lost request or reply within the two-hop path.

This run retained the previous thresholds, firmware, protected radio profiles, endpoint addressing, source binding and local rollback. The changed verifier reports the first failed predicate. Its .39 script SHA-256 was 5e857f57e8bbef6083683bef004af68b333b82bb00de969068abf224159fbbf3. The .39 independent 5 GHz repeater setting returned to zero. Both T2s recovered their original radio state and all four private stages were removed after DFS clearance. No physical A→B handoff timing was collected. [Verifier output](first-failure.txt) [Passive root evidence](passive-root.txt) [Original test](../README.md)

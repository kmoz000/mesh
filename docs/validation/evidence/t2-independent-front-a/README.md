# Physical T2 leaf forwarding with the independent radio policy

On 2026-11-30 a new leaf station on .39 associated with protected front A on .38 while its own 5 GHz radio continued serving the upstream for branch B. The same cohosted station had previously seen A at −26 dBm but lost its upstream AP before associating. In this run the driver reported −25 dBm and brought up the leaf. The leaf endpoint sent two ICMP requests from 198.18.56.2 and received both replies from 198.18.56.1 on the far side of the mesh. The front AP learned that endpoint's MAC on its expected WDS child. This establishes working traffic through one physical parent. [Previous attempt](../t2-protected-front-leaf/README.md)

The .39 router temporarily enabled the vendor's shared 5 GHz independent-repeater flag after both upstreams had already passed protected bidirectional forwarding checks. Stock and private AP readbacks had to report zero before activation and one afterwards. The leaf additionally checked the live identities, radio membership and enabled state of the stock AP, private AP and its own station before association. The 2.4 GHz branch and 5 GHz branch came from distinct protected WDS stations on .38. The 5 GHz front BSSs there shared the upstream station's radio.

| Observation | Result |
|---|---|
| Root-side upstream A check before leaf join | 2/2 from 198.18.54.1; distinct WDS child ath5.sta1 |
| Root-side upstream B check before leaf join | 2/2 from 198.18.55.1; distinct WDS child ath4.sta1 |
| Leaf A service | 2/2 ICMP round trips via A, separate forwarded source 02:50:03:6c:fd:19 |
| .38 A forwarding table | Endpoint dynamically learned on ath4.sta1 in br-a24w |
| Independent .39 A return verifier | Exited 1 without a per-check diagnostic |
| Move to B | Withheld by the coordinator before issuing a move |
| Production 6 GHz witness | 122/122 ICMP replies, RTT min/avg/max 1.550/2.528/5.913 ms |

The A return verifier requires distinct checks of AP authorization, reverse probes sourced at the root, neighbor identity and the root bridge's dynamic forwarding entry. Its exit status does not identify which one failed. No B attempt or handoff latency sample was collected. The station's own 2/2 round trips and .38 bridge evidence were retained independently.

Both wireless configuration digests matched the pretrial values. The .39 5 GHz independent flag returned to the recorded zero. All four temporary stages were removed after the routers returned to their original channels and the .39 5 GHz DFS availability check completed. The ephemeral shared-radio setting was scoped to this trial.

The trial used the guarded coordinator from 53c899e3 and the private leaf holder from 1a2df891. The test uses operator-pinned parents and an independent network namespace for the forwarded leaf endpoint. Its results apply to this fixture on these routers. [Router readbacks](recovery.txt) [Forwarding receipts](verified-paths.txt) [Leaf and AP service](leaf-service.txt)

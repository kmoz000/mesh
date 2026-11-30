# Physical carrier notification comparison

Four fresh, nonreplaceable physical slots are frozen in W1/W2/W3/W4 order. A is the clean ba6c2ca995033ceb65e5fc5367fd6d9742002a28 binary, SHA-256 f21fc9a711fa4c96bfd1e8e5fed1bf6579354b2181ae500d01be25edbebc9a32. B is the clean 72d67905e8ba3f13803f986d7223f8cb62e768b8 binary, SHA-256 e34594c331ec65d6527bdb16d7f0c747ecefffe08c4a1042a3749357a5a42eb8. Both use the same five-second hold and three marked wired TCP return proofs. The physical comparison uses the original polling binary. Its routefailover, uplink and normal-agent role source are identical to those of the polling guest base c0bcdeda.

| Slot | Build | Client source port |
|---|---|---:|
| W1 | A | 53124 |
| W2 | B | 53125 |
| W3 | B | 53126 |
| W4 | A | 53127 |

Use the established authenticated Wi-Fi management path and an independently confirmed wired control path. In each slot, deploy a fresh temporary agent, bring up and verify its private normal service path, admit five passive TCP observers and record the established fixed TCP tuple and socket inode at both endpoints. Drop only the independently guarded relay wired port. Preserve carrier samples, local clock anchors, router route and service receipts, 100 ms bidirectional record sequence, per-path TCP metadata, and independent management through wired return and peer FIN. Recheck the original topology and process/configuration identity after every slot.

Primary timing is the interval from the physical falling edge, bracketed by the last carrier-one and first carrier-zero observations, to verified wired withdrawal and then independently verified Wi-Fi service. Secondary measures are actual carrier-rise to first wired payload each way, maximum receive gap, strict bilateral overlap of Wi-Fi application payload during measured carrier zero and preservation of both socket identities through 420 ordered records per direction. Report each arm regardless of sign or size. Retain all partial results. Stop on any reset, missing evidence or identity, lost management, failed application integrity or incomplete restoration. A strictly timed overlap miss with an intact connection and verified recovery is a measured outcome. No substitute runs.

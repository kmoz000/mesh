# Four authenticated roles with split-band upstream radios

The OpenWrt mac80211_hwsim controller moved leaf L from parent A to parent B.
A reached controller C at 2.4 GHz. B used the same 5 GHz PHY and channel as
both downstream parent BSSs. On C's host, the 5 GHz upstream AP and L's
station shared a PHY. Each host used two PHYs and one network namespace.
Logical roles had separate control sockets and enrollment keys. The service
endpoint occupied a third, veth-only namespace behind C.

Both upstream stations and the leaf negotiated the fixture's SAE/PMF/WDS
profiles. C recorded the two parent bridge MACs on distinct WDS children.
Before and after the move, three agents each reported exactly one backhaul
edge. A and B also observed the other cohosted station's peer and marked that
observation non-backhaul. L's BSSID changed from A's to B's, and C learned
L's bridge MAC on wmbh1.sta1 after observing it on wmbh0.sta1.
[Controller before](C/before.json) · [Controller after](C/after.json) · [Radio layout](radio-layout) · [FDB before](fdb-before) · [FDB after](fdb-after)

A 12 ms SYN/ACK delay affected only A's leaf-facing WDS child. With symmetric
8 Mbit/s endpoint shaping, L measured TCP connect times of 13.494 and
13.288 ms on A and 0.359 and 0.364 ms on B. The measured upload/download
rates were 7.529/7.535 Mbit/s on A and 7.614/7.630 on B. The normal controller
queued B, applied the move and reconciled its result. [Run and binary hashes](run.txt)

A source- and bridge-bound ICMP stream spanned the move. Of 900 packets sent
every 50 ms over 45 s, 891 returned and nine went unanswered. Eight successive
unanswered probes represented 400 ms of sample slots. The longest gap between
successive observed replies was 449.609 ms. All 900 sends met the probe
scheduler's timing validity check. Five independent post-move probes also
returned. [Raw probe samples](continuity.json.gz) · [Phase times in kernel uptime](probe-phases)

At a 16 Mbit/s endpoint cap the controller rolled a separate instrumented trial
back to A. B's download fell from 14.815 to 13.220 Mbit/s despite a faster
handshake, crossing the 10% regression limit. [Rejected candidate](16mbit-rollback.txt)

Use the prerequisites from the [shared-uplink fixture](../hwsim-cohosted-parents/README.md)
and a current Linux ARM64 build of tools/t2-probe. On an exclusive disposable
OpenWrt guest, run
`CA_PARENT_LAYOUT=split-upstream CA_PARENT_PROBE=/absolute/path/to/t2-probe sh tools/vlab/cohosted-parents.sh /absolute/path/to/cameshd`.
The daemon was built at 99be7fbf. The simulation used channels 1 and 149,
deliberately drawn BSSIDs to avoid hwsim's repeating default addresses,
and an injected service degradation. It provides no QSDK hardware handoff
or RF throughput measurement.

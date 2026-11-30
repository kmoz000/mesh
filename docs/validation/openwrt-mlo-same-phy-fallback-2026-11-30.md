# Opt-in same-PHY MLO service fallback in OpenWrt hwsim

This is a VM result for a **dedicated routed service address**, not a claim
that an MLO association survives member failure. The source base is
`91e8120`; the new command path is independent of the published alpha.10
artifact. The final tested ARM64 binary SHA-256 was
`c4bc0f6801b0eb6fc84db68ff25fe1157e89f13814038b5e7accaeb671336b82`.
No T2 radio was changed.

The fixture used **two physical hwsim PHYs**, one AP PHY and one station PHY,
each configured for two channels. A two-link OWE/PMF MLD used 2412 and
2437 MHz. A *separate*, preprovisioned SAE/PMF BSS on the **same AP PHY**
used 2412 MHz, with a separate single-link station on the **same station
PHY** as the MLD client. Both AP-side interfaces joined one service bridge.
The existing MLD address `198.18.78.2/30` owned the preferred default route;
the standby had its own `198.18.79.2/30` source and route to the same TCP
endpoint `198.18.78.1:8080`. Initial source-bound ICMP succeeded on both
paths. [Setup readback](evidence/openwrt-mlo-same-phy-fallback/setup.txt) ·
[same-PHY identities, association and security](evidence/openwrt-mlo-same-phy-fallback/identities.txt).

The opt-in `backhaul service-fallback -same-phy` requires the existing
standby's exact root-owned supplicant socket, SSID, BSSID and primary AP MLD
address. Before load it checks matching local PHY indices, the MLD and
single-link `iw` identities, the standby's SAE/PMF `STATUS` and profile,
exclusive address/route ownership, and source/device-bound TCP service on
both paths. It makes no wireless profile, BSS or radio change. After three
primary service misses, it rechecks standby identity and service and
rechecks the primary immediately before moving the address and route. A
transient primary recovery resets the miss count and continues monitoring.
A failed post-move service probe invokes the existing transaction rollback.
The exact remote AP PHY cannot be attested by the client over the air;
the operator must provision the named BSS on the surviving AP PHY.

We disabled MLD link 1 with hostapd `DISABLE` while link 0 and the separate
SAE BSS remained enabled. The MLO supplicant still reported `COMPLETED` and
the same AP MLD address even though its source-bound service failed.
The fallback command recorded `baseline_verified`,
`primary_service_failed_three_times`, `address_and_route_moved` and
`service_verified_on_same_phy_fallback`. The exact route then resolved
`198.18.78.1 from 198.18.78.2 dev single0`; the original address appeared
on `single0`. Three additional source-bound pings returned **3/3** while
MLD link 1 remained disabled and the standby station reported SAE, PMF 2,
the expected BSSID and `COMPLETED`. [Final command and route receipt](evidence/openwrt-mlo-same-phy-fallback/run-final.txt) ·
[post-move service](evidence/openwrt-mlo-same-phy-fallback/post-final.txt) ·
[command events](evidence/openwrt-mlo-same-phy-fallback/recovery-final.log).

The independent 50 ms probe sent 300/300 scheduled packets with valid timing
and zero missed send deadlines. It received 254 replies, lost 46 consecutive
requests during the handoff, and received all of its final 20 requests. The
last pre-outage reply to first restored reply interval was **2.350 s**.
This is a bounded service-recovery result, not seamless member survival or a
distribution. [Final per-packet trace](evidence/openwrt-mlo-same-phy-fallback/recovery-final.json).
An earlier implementation check with the same fixture had 246/300 replies
and a 2.751 s gap; the final code adds an explicit pre-move primary service
recheck and continues monitoring after a transient recovery.

The ARM64 routefailover tests passed in the same VM, including healthy-MLO
no-move, a transient primary recovery followed by durable failure in the
same monitor run, and post-move rollback failure injection.
[Test log](evidence/openwrt-mlo-same-phy-fallback/tests.txt).
The scripted fixture is [`mlo-same-phy-fallback.sh`](../../tools/vlab/mlo-same-phy-fallback.sh):
stage it with `mlo-survivor.sh`, a current ARM64 `wmeshd` binary and
`t2-probe` in the OpenWrt VM, then run its `up`, `run` and `down` commands.

This mode is explicitly opted in for an **already secure and independently
serviceable** standby BSS. It does not create an AP, repair the MLO station,
qualify QSDK concurrent BSS behavior, or move bridged client traffic. Those
are separate hardware gates. The VM namespaces, hwsim module, staged binaries
and temporary profiles were removed after evidence collection.
[Cleanup receipt](evidence/openwrt-mlo-same-phy-fallback/cleanup.txt).
The [SHA-256 manifest](evidence/openwrt-mlo-same-phy-fallback/SHA256SUMS)
covers the retained receipts and packet traces.

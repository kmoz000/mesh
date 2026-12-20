# Root T2 radio inventory for cross-node roaming

A read-only inventory on 29 November 2026 examined whether a T2 could host a test AP and an independent client radio capable of associating to that local AP and then to another router's AP. The running root router exposed four PCI-backed physical radios.

| Physical PHY | Enabled center frequencies exposed by the driver | Active channel | Stock associated stations |
| --- | --- | --- | --- |
| phy0 | 2412–2462 MHz | 2417 MHz, 20 MHz | 0 |
| phy2 | 5180–5320, 5500–5720 and 5745–5825 MHz | 5745 MHz, 80 MHz | 0 |
| phy3 | 6535–7015 MHz | 6595 MHz, 160 MHz | 1 on the management backhaul |
| phy4 | 5955–6415 MHz | 5955 MHz, 160 MHz | 0 |

The frequency sets come from enabled channels in `iw phy <phy> info`. Each physical PHY reports at most one operating channel, with matching station/AP beacon interval. The root's `mld-phy0` resolves to `/sys/devices/virtual/ieee80211/mld-phy0`. Its active MLD member interfaces report wiphys 2 and 4. The running self-managed 6 GHz regulatory table includes `NO-OUTDOOR`.

Every pair of physical PHYs on the root has disjoint enabled center frequencies. Therefore, a root-hosted independent client cannot associate over the air with a second physical radio on the same root, even if the client is allowed to scan or retune. The unused station capacity on the low 6 GHz AP lets that radio host another same-channel BSS, but does not supply an independent receiving radio. To put one AP on each router and the client on one of those two routers, the router that hosts the client must have two separate radios with overlapping frequency support. This root hardware inventory ruled out that placement on the root. No RF settings were changed and no cross-node client handoff was measured.

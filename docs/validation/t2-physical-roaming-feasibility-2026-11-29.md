# Physical cross-node roaming feasibility on the two T2s, 29 November 2026

Read-only inventory of the live root `.38` and relay `.39`; no radio,
network or service setting was changed.

| PCI-backed band | Root radio/current role | Relay radio/current role | Can supply a third distinct same-band client radio? |
| --- | --- | --- | --- |
| 2.4 GHz | phy0 AP at 2417 MHz/20 MHz | phy0 AP at 2462 MHz/20 MHz | No |
| 5 GHz | phy2 AP at 5745 MHz/80 MHz | phy2 AP at 5580 MHz/80 MHz | No |
| Lower 6 GHz, 5955–6415 MHz | phy4 AP at 5955 MHz/160 MHz | phy4 AP at 5955 MHz/320 MHz | No |
| Upper 6 GHz, 6535–7015 MHz | phy3 production backhaul AP at 6595 MHz/160 MHz, one station | phy3 production backhaul station at 6595 MHz/160 MHz | No spare radio; this is the live management fallback |

Relay's exact supported ranges are phy0 2412–2462, phy2 5180–5825,
phy3 6535–7015 and phy4 5955–6415 MHz. Root has the same four
disjoint PCI-backed ranges. `mld-phy0`/relay phy1 is a virtual MLO
control interface without another PCI radio. Both devices' ordinary
2.4/5/lower-6 GHz AP station tables were empty; the only active root
station was the relay on the upper-6 GHz backhaul. Each physical PHY's
`iw phy` interface combination allows AP and managed VIFs but limits
concurrent operation to **one channel**, with STA/AP beacon intervals
matching.

A station VIF added to an AP's PHY would share that same RF hardware.
On 2.4 and 5 GHz the two stock node APs are currently on different
channels, so such a VIF cannot associate to the other node while its
local AP remains on the stock channel. Retuning both APs to one channel
would still leave a same-device station trying to roam back to its own
AP, which would not demonstrate a separate physical roaming client. The
lower-6 GHz APs share a primary channel, but again consume the only two
lower-6 GHz radios. The upper-6 GHz PHYs are occupied by the production
backhaul and do not overlap the lower-6 GHz radio range.

A qualifying physical cross-node roaming test therefore needs a **third
independent client radio/device** that supports the selected band, plus
root and relay BSSs with matched SSID/security and a client packet source.
The current two-router pair can continue proving AP handoff logic in
simulation or isolated virtual-client tests, but cannot claim measured
physical client roaming between its two nodes from this inventory.

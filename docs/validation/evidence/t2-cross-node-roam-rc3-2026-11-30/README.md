# Two-router roaming preflight on T2 hardware

On 30 November 2026 both routers had Ethernet carrier and a route to the other's wired address via eth0. Each listed four PCI-backed radios. On each box, all six pairs of PCI-backed radios had zero enabled center frequencies in common. Each physical radio advertised one simultaneous operating channel. The additional `mld-phy0` resolved to a virtual sysfs path and advertised frequencies already present on physical members. The existing 6595 MHz backhaul had one authorized PMF station. [Device readbacks](inventory.txt)

For a single physical station to roam between a BSS on each router, it must be able to receive the local BSS as well as the remote BSS. Neither T2 has an independent local radio that can receive its own AP's channel. Adding a compatible managed-mode radio to either box would make the topology possible with two router chassis. Wired connectivity already supplies the inter-AP path. The preflight used read-only commands. No roaming attempt or service-gap measurement was made.

The previous ten physical protected transfers used two BSSIDs on a single AP radio. They provide a reference for a new cross-node test once a client radio is available. [Ten-handoff result](../../t2-managed-protected-roam10-root-2026-11-30.md)

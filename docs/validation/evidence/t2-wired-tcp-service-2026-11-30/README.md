# TCP-triggered wired failover on two physical T2s

One running normal `cameshd agent` moved a dedicated IPv4 address and its service host route from the physical Ethernet VLAN to the existing associated 6595 MHz station, then returned them to Ethernet. Source-bound HTTP requests retrieved the same expected body from the same listener on all three paths. The modified binary was built from clean commit `b4436c50e71f90640bb3fbd0170f2368a7213d04`, SHA-256 `961d27373e4e6527160a64df5967f68fe1eefc75ac6ba7f39f19cf9818fc1226`, after RC3.

| Relay agent event | Relay UTC |
| --- | --- |
| Baseline verified | 12:47:38.770 |
| Third wired TCP failure | 12:47:41.485 |
| Dedicated address and route moved | 12:47:41.972 |
| Wireless service verified | 12:47:42.092 |
| Restored wired service verified | 12:47:48.951 |

The relay agent took 608 ms from declaring the third failure to verifying service on Wi-Fi. The root's TCP drop rule was installed and removed 3.88 s apart on its own uptime clock. The logs do not precisely bound the cross-device fault-injection-to-failover interval. This trial verified new connections and their payloads; it did not measure continuity of an established stream. [Agent log](hardware/39-agent-log) · [Fault](hardware/38-fault) · [Fault cleared](hardware/38-wire-returns)

**Path evidence.** The relay retained one independent source per medium, each with a separate source-policy table. Its additional movable address owned the service /32. The agent checks the kernel route from each source and dials TCP from that address with `SO_BINDTODEVICE`. The two root-side gateways occupied separate namespaces, each forwarding only private TCP flows to one HTTP listener in a third namespace. The Ethernet gateway received its traffic through tagged Ethernet. The wireless gateway used a MACVLAN on the existing AP bridge, which had no physical Ethernet member. Private static neighbours identified the wireless gateway and client. [Preflight and both HTTP smoke tests](hardware/39-start) · [Fixture configuration on root](root-hw.sh) · [Relay configuration](relay-hw.sh)

The root dropped TCP at the wired gateway while the underlying Ethernet link negotiated 100 Mb/s full duplex and carrier remained up. After deleting the trial wired neighbour, the relay learned it again and received a 0.528 ms gateway ping during the fault. The wireless gateway independently counted 15 inbound packets and nine replies for the movable TCP source by the fallback readback. Its local ingress capture recorded 47 lines over the run; the root AP netdev tap saw zero. The capture and gateway counters supplement the independent relay source/interface checks. [Fresh ARP](hardware/39-fresh-arp) · [Wired and wireless gateway counters](hardware/38-counter-fault) · [Capture counts and excerpt](hardware/38-rf-witness)

**Application and management.** The relay read the expected HTTP body with its movable source on [initial wired](hardware/39-wired), [wireless](hardware/39-wireless) and [restored wired](hardware/39-returned) paths. The stock backhaul source returned one management ping at each checkpoint. The stock daemons retained their PIDs, the default routes and original wireless configuration passed before/after comparisons, and Ethernet management remained accessible. The temporary agent used its own disconnected control-plane veth pair. The root and relay removed all test namespaces, addresses, links, routes and stages. [Root cleanup](hardware/38-clean-readback) · [Relay cleanup](hardware/39-clean-readback)

Two setup attempts stopped before a fault. The first exposed the target BusyBox restriction on fractional sleep, and both nodes rolled back. The second stopped at the independent wireless-source smoke test and left a failed trial gateway neighbour. The scored run used `usleep` and explicit neighbour identities on the private wireless path. The wired path learned its neighbour dynamically.

A separate ARM64 OpenWrt guest ran the same candidate against a real virtio Ethernet pair connected to a private QEMU hub and a simulated WPA3-SAE/PMF station. A TCP-only drop triggered the same move and return. The three HTTP body checks passed, and the guest returned its two spare NICs to their original state. [Guest output](guest.txt) · [Reproducible guest fixture](../../../../tools/vlab/wired-service-agent.sh)

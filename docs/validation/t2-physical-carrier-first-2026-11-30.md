# First physical Ethernet carrier-loss trial on T2

On 2026-11-30, the relay T2 at 10.255.255.39 used a guarded Qualcomm SSDK port-1 poweroff/poweron to make its actual `eth0` carrier fall while a distinct 6 GHz management path remained available. The root T2 at 10.255.255.38 supplied an isolated native 5 GHz four-address WDS AP, an Ethernet VLAN 4091 path, and a DHCP service. The client MAC `02:ca:fe:88:00:03` obtained `198.18.88.3/29` from server `198.18.88.4`; the wired and WDS paths led to `198.18.88.1`.

The relay carrier changed 1→0 at uptime 322854.47 and 0→1 at 322856.65. The production-derived event-driven Manager selected `csta88` at 00:59:08.647 UTC and restored `eth0.4091` at 00:59:14.432 UTC. Root independently matched 57 client TCP SYN/SYN-ACK pairs on native WDS between 00:59:08.648 and 00:59:14.242, including at least ten in the strict 00:59:09–10 carrier-down interval with no wired pair. Wired responses returned after the port recovered. The 100 ms source-bound client probe had 788/800 successes and a longest observed last-good to next-good gap of 1.206 s. This is a guarded isolated flow, not an unplugged cable or a production bridge change.

The concurrent iperf3 session was already stalled before the physical fault and cannot qualify existing-session continuity. The first-trial raw relay logs are in [evidence/t2-physical-carrier-first-2026-11-30](evidence/t2-physical-carrier-first-2026-11-30). Root companion traces are in its independent hardware report.

Relay cleanup restored stock ath1 5580/80, SSDK port-1 enabled and `eth0` carrier 1; the private STA, VLAN, bridge, namespace, and exact temporary Wi-Fi SSH firewall rule were removed. The boot ID stayed `ca6c9a17-1b59-4e82-9844-dee69d2c5a70`.

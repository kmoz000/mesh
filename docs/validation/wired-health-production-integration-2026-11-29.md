# Wired health in the production bridge failover path, 29 November 2026

`uplink_failover=1` previously treated carrier as wired health. A powered
switch could keep carrier up while the upstream gateway or wired segment was
unreachable. The bridge manager could also restore that path on daemon stop.

The opt-in manager now probes an IPv4 target with raw ARP on the
configured wired path. `uplink_health_target=auto` reads the IPv4 default
gateway of the configured bridge from `/proc/net/route` on each sample; an
explicit on-link IPv4 address can be used when the LAN has no bridge default
route. The default is empty and retains the former carrier-only behavior. The
probe uses ARP sender IP zero, so it does not claim the bridge's address when
the wired port is detached. An ARP protocol socket missed replies when the
wired port was attached to a Linux bridge and caused repeated wired/mesh
flaps in the lab. The corrected socket uses an Ethernet packet tap bound to
the physical wired port before bridge receive processing. A kernel BPF filter
admits only ARP replies under load. The reply must arrive on that port as a
directed inbound packet, name the exact target IPv4, and target the probe's
MAC with protocol address zero. It never changes an address, route, firewall
rule, or an unrelated interface. Target/configuration/socket errors hold the
existing bridge topology.

At the 500 ms agent tick, two failed target probes permit a move to an
already associated four-address mesh station. Carrier loss remains immediate.
Four consecutive healthy probes are needed to restore wired. A daemon stop
with mesh forwarding requires that stable history plus a fresh wired probe;
otherwise it leaves mesh forwarding. The existing duplicate-address
preflight and verify-detached-before-attach transaction remain mandatory.

Local regression tests exercise carrier-up target loss, recovery, probe
errors, stable stop behavior, gateway selection by bridge, and reply matching.
The existing `tools/uplink-lab.sh` now runs the production `uplink.Manager` in
three isolated Linux namespaces with a continuous client-to-root stream. It
kept veth carrier at `1`, removed the remote wired port from its root bridge,
confirmed mesh selection and client forwarding, stopped/restarted the
manager during the fault, then restored the remote bridge port and confirmed
exactly one wired restoration with no subsequent flap. A negative control
put a fake target address on a third, client-side bridge port; the port-bound
probe correctly returned false. The final run had 160/160 ICMP replies at
100 ms scheduling, largest reply gap 2.145 s across fault/restart/recovery,
and exactly one mesh and one wired transition. This is a synthetic Linux
veth/bridge result, not a QSDK client throughput measurement.

The lab does not prove that a QSDK bridge member emits and receives raw ARP
identically or that the chosen gateway answers ARP sender-IP-zero requests.
A gateway ARP reply proves only L2 reachability of that target, not Internet
service, DHCP, or the five-second application recovery target on hardware.
A guarded trial with a real four-address client path remains required before
enabling the feature or changing release claims.

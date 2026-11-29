# Wired health in the production bridge failover path, 29 November 2026

`uplink_failover=1` previously treated carrier as wired health. A powered
switch could keep carrier up while the upstream gateway or wired segment was
unreachable. The bridge manager could also restore that path on daemon stop.

The opt-in manager now probes an IPv4 target with raw ARP bound to the
configured wired port. `uplink_health_target=auto` reads the IPv4 default
gateway of the configured bridge from `/proc/net/route` on each sample; an
explicit on-link IPv4 address can be used when the LAN has no bridge default
route. An empty target retains the former carrier-only behavior. The probe
uses ARP sender IP zero, so it does not claim the bridge's address when the
wired port is detached. It never changes an address, route, firewall rule, or
an unrelated interface. A returned reply must match the wired port and
target. Target/configuration/socket errors hold the existing bridge topology.

At the 500 ms agent tick, two failed target probes permit a move to an
already associated four-address mesh station. Carrier loss remains immediate.
Four consecutive healthy probes are needed to restore wired. A daemon stop
with mesh forwarding requires that stable history plus a fresh wired probe;
otherwise it leaves mesh forwarding. The existing duplicate-address
preflight and verify-detached-before-attach transaction remain mandatory.

Local regression tests exercise carrier-up target loss, recovery, probe
errors, stable stop behavior, gateway selection by bridge, and reply matching.
They do not prove that a QSDK bridge member emits ARP while detached or that
the chosen gateway answers ARP sender-IP-zero requests. A gateway ARP reply
also proves only L2 reachability of that target, not Internet service,
downstream client forwarding, DHCP, or the five-second application recovery
target. A guarded hardware trial with a real four-address client path remains
required before enabling the feature or changing release claims.

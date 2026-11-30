# Wired failover duplicate-address preflight

**Update later on 29 November:** the [guarded relay LAN qualification](t2-relay-unique-lan-trial-2026-11-29.md)
removed the duplicate `192.168.200.1/24` address. This document records the
earlier failed preflight; client forwarding and wired failover remain
unqualified.

The opt-in bridge selector now probes the associated but unbridged four-address
mesh station for another device advertising an IPv4 address assigned to the
relay LAN bridge. It sends at most three ARP probes per address with a 100 ms
receive bound and checks at most four bridge IPv4 addresses. A positive reply
or a probe error stops the handoff **before** the wired port is detached.
The selector does not change the radio, IP address or route during the check.
Silence is not proof that client traffic forwards; a physical client still
needs the acceptance test in [T2 qualification gates](t2-qualification-gates.md).

An isolated privileged Linux container with root, relay and client network
namespaces exercised the production `uplink.Manager` and `LinuxOps`. The
normal wired loss and restore trial retained 115/120 of the 100 ms client
probes; its maximum reply gap was 0.645 s. With root and relay both assigned
`10.77.0.1/24`, the ARP preflight detected the duplicate root address over
the unbridged simulated mesh port. The selector logged the conflict and left
the wired port attached while the mesh port remained outside the relay bridge.
The reproducible test is `sh tools/uplink-lab.sh build/uplink-lab-result.txt`.

On 29 November 2026 UTC, a temporary ARM64 binary invoking the same
`LinuxOps.OwnAddressConflict` method ran on the live relay without changing a
bridge or radio. The relay reported `192.168.200.1/24` on `br-lan` and
`10.98.98.2/30` on `wmbhsta0`; the probe returned `conflict=true`. The test
binary was removed. This verifies that the conflicting upstream address is
observable over the current QSDK backhaul. It does not replace the required
unique-address configuration or qualify a physical cable-loss/client-
forwarding trial. The runtime feature remains opt-in and excludes MLO
forwarding.

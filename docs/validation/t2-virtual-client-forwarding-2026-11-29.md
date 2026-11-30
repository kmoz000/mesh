# T2 disposable virtual-client forwarding check — 29 November 2026

This was one bounded client-origin L3 trial on the relay's existing routed
three-address backhaul. It did not change radio, bridge uplink ownership,
firewall, qdisc, UCI or daemon settings. It is **not** an over-the-air `ath3`
client or a physical wired-client trial.

## Preflight and guard

Relay `br-lan` held `192.168.200.2/24` with only `ath3` attached. The
associated `wmbhsta0` held `10.98.98.2/30`, with a source-bound route to root
`10.98.98.1` over that station. IPv4 forwarding was enabled. `wmtest3` used a
disposable network namespace, veth pair and static `192.168.200.252/24`
address outside the relay's DHCP pool. Its default gateway was relay `.2`.
The [exact script](evidence/wired-virtual-client-nov29/wmtest3-client.sh)
checked the LAN/backhaul baseline, armed a 45-second local cleanup timer,
and removed its veth, namespace and marker with a shell trap. The final
trial used unique names so earlier timers could not touch it.

Two earlier setup attempts were excluded from the result. The first used a
fractional `ping -i 0.1` unsupported by this BusyBox image. The second reused
the first trial's marker and was removed by its still-running cleanup timer.
Both left no namespace or veth. The final trial used a unique marker and a
one-second ping interval. No retry or packet result from the earlier attempts
was counted.

## Client-origin result and drop point

The [raw client trace](evidence/wired-virtual-client-nov29/wmtest3-client-result2.txt)
shows `2/2` replies from relay gateway `192.168.200.2`, then `0/5` replies
from root radio address `10.98.98.1`. The client route selected gateway `.2`
on its veth, and relay route lookup for source `.252` selected `wmbhsta0`.
The [relay firewall readback](evidence/wired-virtual-client-nov29/wmtest3-firewall-after.txt)
showed five packets/420 bytes entering `FORWARD` from `br-lan` and five
packets/420 bytes reaching its final `reject` rule. Its LAN-to-WAN accept rule
matches `eth0`, while the requested route selected `wmbhsta0`. The matching
counters support a relay firewall rejection; they are after-only counters,
not a packet capture that independently identifies every frame.

The [root readback](evidence/wired-virtual-client-nov29/wmtest3-root-readback.txt)
selected `br-lan` as the return route to client `.252`. No `.252` neighbor or
conntrack flow remained when checked afterward. Those late observations do
not prove whether a request arrived at root. Even after a firewall policy
change, this three-address path would still need a proven return path for
the client address; a local gateway ping cannot provide that proof.

After the final run, the `wmtest3` and earlier `wmproof` namespaces, veths,
active markers and watcher processes were absent. Relay retained boot ID
`ca6c9a17-1b59-4e82-9844-dee69d2c5a70`, LAN `.2`, `wmbhsta0` source route,
and `COMPLETED` association to `02:03:7f:12:dd:df` at 6595 MHz. Temporary
scripts and trace files were removed from both routers after download.

The current routed profile therefore **fails client-to-root forwarding** for
this virtual client. This is stronger evidence than local DHCP, but it does
not certify a future four-address bridge or physical wired failover. The next
implementation must explicitly provide forward and return packet paths,
then prove them with a real client while preserving one selected bridge
uplink and rollback.

## Raw SHA-256

| File | SHA-256 |
| --- | --- |
| `wmtest3-client.sh` | `4882523a4f6a15f788b90c0b81b207f681dd1b61f34af1f07f0599e37accbff0` |
| `wmtest3-client-result2.txt` | `4e54ac083e2715c79ed7df7f8fe330b09da21aa1fe484e70ebbc15b9ea472b8e` |
| `wmtest3-firewall-after.txt` | `62ba4d3cfa9c769f1bc9e483f00ad2ac1fb55d609d030d990420b0c604511f2f` |
| `wmtest3-root-readback.txt` | `94453a01dc02c068643745859fb4a0abccde0f7bfb515042c8fa14acaee00ea2` |

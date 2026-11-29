# T2 relay unique LAN address qualification — 29 November 2026 UTC

## Outcome

Relay `10.255.255.39` now persistently uses **192.168.200.2/24** on
`br-lan`; root `10.255.255.38` remains **192.168.200.1/24**. Relay keeps
its own DHCPv4, DHCPv6 and RA enabled. Its DHCPv4 pool moved from start=2,
limit=250 to start=3, limit=249, yielding `.3–.251` and excluding the
relay's `.2` gateway. A disposable network-namespace DHCP client received
`.215/24` from `.2` with router option 3 and DNS both `.2` before commit.
No physical client or wired cable was available. This qualifies local relay
DHCP semantics and removes a duplicate LAN address; it **does not** qualify
ath3 client forwarding, a four-address bridge, or wired uplink failover.

The live postcommit readback shows relay UCI `.2`, DHCP `3/249/0/server/server`,
only `br-lan .2/24`, generated dnsmasq range `.3–.251`, and config SHA-256
`84e97037b342a1e6e0a0699fba1e392f51538d6498d28d27c8d637841c40039d`
(network) and `2a8ee46cb71d8137b8598d430c9c4283c856b3d0687ceb85936138ad58a5b8bd`
(DHCP). Root retained `.1` and DHCP enabled. Both devices kept boot IDs,
installed wmeshd hash, station association and their routes. The relay's
`eth0` default route and `wantastic0` management route were unchanged. The
host's tunnel route to the devices is not proven independent. The global
active marker, per-trial active marker and S14 boot restore hook are absent;
the committed marker and exact original UCI snapshots remain in
`/root/wmesh-lan-nov29f/` on the relay.

## Guard and trial sequence

`tools/t2-relay-unique-lan-guard.sh` restricts apply to the known T2 state:
installed daemon hash, boot/interface identities, empty relay Wi-Fi client
inventory, no wired client carrier, no DHCP leases, healthy eth0/wantastic0
management and source-bound wmbhsta0 route. It stages hashed UCI snapshots,
an early S14 boot restore hook, and a detached uptime watchdog *before*
changing files. A 30–180 second trial requires `WMESH_LAN_APPLY=YES`; a
persistent commit requires `WMESH_LAN_COMMIT=YES` after live verification.
An explicit restore replays both original UCI files. The guard never changes
eth0, wmbhsta0, radios, bridge membership or wmeshd. Eight BusyBox ash mock
router tests passed, including local DHCP profile, address ordering, timer,
boot restore, active-marker cleanup and commit gate. They do not prove QSDK
client or wired failover behavior.

| Trial | Live finding | Final state |
| --- | --- | --- |
| `nov29a`, initial guard SHA `5a3636bc6202eb7a76000e451ac19ddbdf1b7af82d5d44b35c04f621a5e09daf` | `trial_verify` failed; exact predicate was **not recorded**. The watchdog also reported path/config drift. | Restored original files/address within about 3 seconds. |
| `nov29b`, diagnostic guard SHA `9096e1dbb156a7317bb958eb760f909da0b2dcd0a42c04b431594f3236e6ad00` | `trial_check=lan_address`: post-apply `br-lan` had **no IPv4 address**, while UCI showed `.2`. Linux removes same-prefix secondary IPv4 addresses when the primary `.1` is deleted; reproduced in a disposable NET_ADMIN container. | Restored `.1` and original DHCP. |
| `nov29c`, corrected address-order guard SHA `96ea787b24b197f7aef2ef152f67b277ef7ec0c641462971dbe428f9eac50b3c` | Delete `.1` before adding `.2`; unique `.2` and disabled DHCP profile passed live checks. | Explicitly restored original UCI hashes, `.1`, DHCP and hook. |
| `nov29d`, same corrected guard | Second full-profile trial passed, but disabling relay DHCP cannot be persisted without a proven path from ath3 clients to root DHCP. wmbhsta0 is routed outside br-lan. | Explicitly restored. |
| `nov29e`, address-only profile SHA `fa5bbf829219950fbf0b31abd4ae05b0cdd1924122f616e3bd9a199f5f883a83` | DHCP stayed enabled but dnsmasq generated pool `.2–.251`, including relay `.2`. | Explicitly restored. |
| `nov29f`, local DHCP profile SHA `256f0dbb793e2c9f67b55d2785534a2eaf23e523fea4f0307fa74e6776109b0b` | Unique `.2`, DHCP pool `.3–.251`, virtual client lease/gateway and all live routes passed under 90-second guard. | Committed after exact live checks; guard hook/active markers cleared. |

The first attempt's failure is not assigned to the later identified address
ordering defect because it did not capture its exact failed predicate. The
second attempt has the authoritative missing-address snapshot. The final
checked-in guard additionally clears its historical per-trial active marker
in the commit action; the deployed `nov29f` guard was followed by explicit
removal of that marker after commit, leaving the same verified final state.

The disposable client used `ip netns`, a veth pair and `udhcpc` attached to
relay `br-lan` for one lease. A separate 25-second cleanup timer and shell
trap removed the test veth and namespace; neither remained after the test.
This exercises local bridge DHCP and offered gateway, not ath3 over-the-air
client service. The relay firewall has lan-to-wan forwarding and WAN
masquerade, with the default route over eth0, but actual client Internet
forwarding was not measured.

## Continuous path observations and limits

Each row used source-bound `10.98.98.1↔10.98.98.2` probes every 100 ms with
valid timing and zero scheduler misses; host overlay `fping` also overlapped
apply, validation and restore or commit. Counts below are received/sent in
each direction and host replies from root/relay. No observed loss is a
bounded-window result, not a reliability guarantee.

| Trial | Radio root→relay | Radio relay→root | Host root/relay replies | Host loss |
| --- | ---: | ---: | ---: | ---: |
| `nov29a` | 1200/1200 | 1200/1200 | 1399/1399 | 0 |
| `nov29c` | 1000/1000 | 1000/1000 | 1149/1148 | 0 |
| `nov29d` | 1000/1000 | 1000/1000 | 1149/1149 | 0 |
| `nov29e` | 800/800 | 800/800 | 949/949 | 0 |
| `nov29f` | 950/950 | 950/950 | 1099/1099 | 0 |

Raw readbacks, probes and host logs are under `raw/lan-unique-nov29[a-f]/`
with SHA-256 manifest `t2-relay-unique-lan-trial-2026-11-29.sha256`.
The outstanding qualification is a real ath3 client DHCP/Internet test and
a wired uplink failover test with a cable; neither result is claimed here.
The previous candidate21 wired-client guard hard-codes relay `.1` as its
baseline. It must not run on this new `.2` configuration without an updated
preflight, rollback snapshot and new disposable-VM validation. Relay DHCP
remains the authority for its isolated client LAN until a proven four-address
bridge and root-DHCP handoff can replace it.

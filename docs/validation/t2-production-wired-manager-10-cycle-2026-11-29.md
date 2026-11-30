# T2 production wired Manager: ten isolated client-bearing cycles

Date: 29 November 2026. Source under test: `00ca5bd`; executable SHA-256:
`c286bf322c2e2db9a421a30e49649a50cf255a49a9ee286e7b4d6354feb5e8e5`.
This repeated the [first live isolated trial](t2-production-wired-manager-2026-11-29.md)
with a 300-second local watchdog on each router. The production daemon,
management/default routes, existing 6 GHz association, client APs, and base
Ethernet interfaces were not changed.

The root and relay used owned `eth0.4091`, `cab90`, and `cag90` interfaces.
`cag90` carried Ethernet in GRE over the existing real 6 GHz single-link IP
path. An independent relay veth client in namespace `caclient90` at
`198.18.90.3/29` made 600 TCP connections at 120 ms spacing to the root's
existing TCP/5201 listener at `198.18.90.1`. The root guard automatically
detached only its owned VLAN bridge port for 2 seconds, restored it for
3 seconds, and repeated that sequence ten times. Both VLAN and base Ethernet
carrier remained `1` throughout. The root separately decoded the same
client's TCP SYN and SYN-ACK on the outer 6 GHz GRETAP path.

The production `uplink.Manager`, run by the thin 500 ms harness, selected
`cag90` exactly ten times and restored `eth0.4091` exactly ten times. The
stream had **470/600 successful connections**, with a successful first and
last attempt. Each fault created one main interruption; the longest time
from its first failed attempt to the next success was **1.680 seconds**.
There were eight additional isolated single failed attempts (about 120 ms
each) between the main bursts. The Manager logged two `EINTR` ARP receive
errors near the start; they held the existing bridge topology, and every
cycle still completed. The recorded Manager and client traces are in
[`evidence/t2-wired-manager-10-cycle-2026-11-29/`](evidence/t2-wired-manager-10-cycle-2026-11-29/).

| Cycle | First failed attempt | Failed attempts | Gap to next success, ms | Radio selected UTC | Wired restored UTC |
| ---: | ---: | ---: | ---: | --- | --- |
| 1 | 139 | 14 | 1679.821 | 22:34:14.246 | 22:34:16.672 |
| 2 | 183 | 11 | 1320.064 | 22:34:19.246 | 22:34:22.161 |
| 3 | 227 | 13 | 1560.577 | 22:34:24.727 | 22:34:27.170 |
| 4 | 270 | 11 | 1320.754 | 22:34:29.686 | 22:34:32.170 |
| 5 | 314 | 13 | 1560.905 | 22:34:35.205 | 22:34:37.685 |
| 6 | 357 | 12 | 1440.226 | 22:34:40.216 | 22:34:42.661 |
| 7 | 401 | 14 | 1679.607 | 22:34:45.705 | 22:34:48.161 |
| 8 | 445 | 12 | 1440.264 | 22:34:50.797 | 22:34:53.142 |
| 9 | 488 | 10 | 1199.152 | 22:34:55.720 | 22:34:58.632 |
| 10 | 532 | 12 | 1439.905 | 22:35:01.166 | 22:35:03.651 |

Root's independent packet classification found **50 matching client TCP
SYN/SYN-ACK pairs on GRETAP** in the ten strict fault windows, **zero on
VLAN** in those windows, and **95 matching pairs on VLAN** in the strict
restored windows. Root's per-cycle receipt and captures are recorded in its
separate `t2-wired-root-campaign-2026-11-29.md` report and `phases.tsv`.
Thus the packets actually followed the selected path; the selection log was
not the only evidence.

After the stream finished, Manager stop left the healthy wired port selected.
The relay removed the owned bridge, VLAN, tunnel, client namespace, scoped
GRE INPUT rule, binaries and timers. Its boot ID stayed
`ca6c9a17-1b59-4e82-9844-dee69d2c5a70`, `eth0` carrier was `1`, management
still routed through `wantastic0`, and `10.98.98.1` still routed through
`wmbhsta0`. Root independently removed its matching artifacts and reported
unchanged boot/config, base bridge ownership and a successful 1.865 ms
source-bound backhaul probe.

This campaign demonstrates ten deterministic, client-bearing bridge
handoffs on these routers with a real 6 GHz IP underlay and <5-second
observed interruptions. GRETAP encapsulates over the existing three-address
Wi-Fi association. It does **not** qualify native four-address Wi-Fi client
bridging, cable carrier loss, end-to-end Internet health, DHCP, roaming, or
MLO link survival. The ARP `EINTR` behavior is a small implementation issue
for a later exact binary; results above apply to the tested hash only.

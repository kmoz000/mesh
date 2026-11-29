# T2 MLO management route audit, 29 November 2026 UTC

This is a read-only current-state audit before another QSDK MLO root rearm.
The prior combined VIF-create/bridge/BSS trial was followed by loss of host
access to both routers until its local watchdog cleaned up. Its supposed
Ethernet SSH forward traversed a tunnel, so the control path was not
independent of the failed path.

The [host route auditor](../../tools/t2-mlo-host-route-audit.py) now makes
that dependency check repeatable. On this Mac, it returned exit status 2:

| Host destination | Host route interface | Classification |
| --- | --- | --- |
| Root management `10.255.255.38` | `utun0` | tunnel |
| Relay management `10.255.255.39` | `utun0` | tunnel |
| Apparent Ethernet SSH forward `192.168.24.250` | `utun5` | tunnel |

The result is `blocked_tunnel_or_loopback` and
`independent_management_proven=false`. Even a physical-looking host route
would only be a candidate; it would not prove that SSH survives a radio or
overlay outage. The tool never returns independent-management proof.

Fresh read-only SSH confirmed that root still has boot ID
`f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35` and installed `wmeshd` SHA-256
`921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647`.
Its retained `wmmld0` (ifindex 37) has no bridge master; `wmml1` (52) and
`wmml3` (53) remain DOWN under that MLD; `wmml2` is absent. Stock `wmbh0`
and `wmbh1` remain UP on `br-lan`. The root route to the relay management IP
uses `wantastic0`, and the source-bound backhaul route to `10.98.98.2` uses
`br-lan`. Relay boot and binary hash are unchanged; `wmbhmld0` is DOWN with
NO-CARRIER, all three `wmbhml*` links are absent, and `wmbhsta0` remains
`COMPLETED` to `02:03:7f:12:dd:df` at 6595 MHz with `10.98.98.2`.

These are contemporaneous terminal readings, not preserved raw SSH logs.
They confirm there is still no two-link station baseline. With the host
management path tunnel-dependent, a bridge-only, BSS-only, relay-association,
or link-loss MLO mutation would repeat the failed safety gate. The next
active trial requires a genuinely independent host-reachable management path
that is tested for outage survival, along with the existing router-local
watchdog and source-bound traffic probes. No AP, radio, route, bridge,
supplicant, or daemon setting changed in this audit.

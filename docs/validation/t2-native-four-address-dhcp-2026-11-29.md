# T2 native WDS DHCP continuity, 29 November 2026

An isolated client namespace behind relay `.39` used MAC
`02:ca:fe:88:00:03` and began with **no IPv4 address**. Root `.38` ran an
isolated dnsmasq server in a disposable network namespace at
`198.18.88.4/29`, reserving `198.18.88.3/29` only for that MAC with a
120-second lease. The root also had a private `ath4` Multi-AP/WDS BSS with
dynamic `ath4.sta1` and a VLAN 4091 Ethernet port in the same isolated
bridge. Relay used `csta88` with `4addr: on` and the production uplink
Manager. Neither production address, route, wireless configuration nor
physical Ethernet port was changed.

The client ran BusyBox `udhcpc` continuously. Its real DHCP exchanges and
source-bound TCP/5201 checks were:

| Phase | Manager selected | DHCP event | Lease/server/MAC retained | TCP connects |
| --- | --- | --- | --- | ---: |
| Initial wired | `eth0.4091` | `bound` 23:10:35 UTC | `.88.3`, `.88.4`, `02:ca:fe:88:00:03` | 20/20 |
| Root VLAN detached | `csta88` | `renew` 23:11:35/36 UTC | same, 120 seconds | 20/20 |
| Root VLAN restored | `eth0.4091` | `renew` 23:12:16 UTC | same, 120 seconds | 20/20 |

Root independently captured DHCPREQUEST/ACK and client TCP over the native
WDS port during the wired fault and DHCPREQUEST/ACK again over the VLAN
when restored. The relay client address never changed and its lease script
preserved the address during renewals. The raw event log, udhcpc log,
Manager log, and per-phase TCP CSV files are in
[`evidence/t2-native4-dhcp-2026-11-29/`](evidence/t2-native4-dhcp-2026-11-29/).

A separate attempted **relay VLAN admin-down** exposed a real platform bug:
QSDK returned `EINVAL` reading `/sys/class/net/eth0.4091/carrier` while
the disposable VLAN was administratively down. The Manager logged
`uplink: wired carrier: read ... invalid argument` repeatedly and did not
select WDS. We restored the VLAN admin-up, then used root bridge-port
detachment for the completed DHCP continuity sequence. The original
failure remains in `dhcp-manager.log`; the resulting production fix requires
its own live validation.

The relay explicitly removed its client namespace, VLAN, bridge and station,
restored `ath1` to 5580 MHz/80 MHz, and verified unchanged boot ID and
`/etc/config/wireless` hash, Ethernet carrier `1`, management route via
`wantastic0`, and primary 6 GHz backhaul route via `wmbhsta0`. Root's
independent guard removed its DHCP namespace, VLAN and test AP. This proves
same-client DHCP continuity under an injected isolated path fault, not
physical cable removal, consumer roaming or general production LAN DHCP.

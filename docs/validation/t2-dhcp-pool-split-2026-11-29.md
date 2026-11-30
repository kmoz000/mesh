# T2 DHCPv4 pool split, 2026-11-29

## Scope and preflight

Two live T2 routers shared `192.168.200.0/24`: root `192.168.200.1`, relay `192.168.200.2`. Root dnsmasq offered `.2–.251`, including the relay gateway; relay offered `.3–.251`. Both pools overlapped. Root had no lease rows. Relay had one lease, `.215` for `66:40:d2:5f:33:5a`, from the prior disposable client test. Queried hostapd sockets had no associated clients. Both routers had the expected management and `10.98.98.0/30` radio path.

The QSDK `/etc/init.d/dnsmasq` implements `reload_service()` with `rc_procd start_service` and `procd_send_signal dnsmasq`; it does not call the network or Wi-Fi init scripts. The guarded trial changed only `/etc/config/dhcp` and ran `/etc/init.d/dnsmasq reload`. No `ifdown`, `ifup`, network reload, Wi-Fi restart, or daemon replacement was used.

## Guard and correction

`tools/t2-dhcp-pool-guard.sh` snapshots the exact DHCP file, creates a local timed watchdog and early boot restore hook, verifies the radio/management path and dnsmasq's generated range, and removes the hook only after explicit commit. It refuses unexpected UCI ranges, root leases, relay leases other than the known `.215` lease, active associated clients, and other active maintenance guards. The source guard's retry exits if a commit races with a watcher decision; boot recovery keeps its marker if the restored dnsmasq runtime cannot be verified.

This guard is specific to the observed two-node T2 baseline. The disposable
DHCP checks added lease rows after commit, so its original preflight cannot
be rerun unchanged. It is retained for audit, not as a general upgrade script.

The first root start attempt hit a guard bug before any UCI mutation: it tried to read the relay-only `wmbhsta0` interface on the root. The original file was restored and active markers cleared. The guard was corrected to record that interface only on the relay; the second root attempt and relay attempt passed. This first-start failure is a guard validation event, not a radio fault.

## Committed live result

| Router | DHCP start/limit | Generated dnsmasq range | Lease state | dnsmasq syntax | Boot ID |
|---|---:|---|---|---|---|
| Root `.38` / LAN `.1` | `3` / `124` | `.3–.126` | no pretrial leases; test `.115` | `syntax check OK` | `f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35` unchanged |
| Relay `.39` / LAN `.2` | `127` / `125` | `.127–.251` | `.215` preserved; test `.137` | `syntax check OK` | `ca6c9a17-1b59-4e82-9844-dee69d2c5a70` unchanged |

Both pools are disjoint and exclude the router addresses `.1` and `.2`. On each router, exact UCI values matched the generated `/var/etc/dnsmasq.conf.cfg01411c` range after reload and after commit. Each watchdog reported a healthy trial with no drift events. Final checks found no active marker, early boot hook, or guard process. Root dnsmasq PID changed from `2028` to `8457`; relay PID changed from `18597` to `28923`, consistent with dnsmasq-only reload.

The repository's `t2-probe` sent ICMP every 100 ms for five seconds per direction and path. Each of four source-bound runs sent 50 packets, received 50, and reported zero loss and zero estimated no-reply interval. Raw JSON is in [evidence/t2-dhcp-split-2026-11-29](evidence/t2-dhcp-split-2026-11-29/).
The [SHA-256 manifest](evidence/t2-dhcp-split-2026-11-29/SHA256SUMS)
covers the four probe files and both trial scripts. An independent postcommit
readback confirmed both boot IDs, exact UCI and generated ranges, the expected
lease rows, running dnsmasq, and cleared guard markers.

## Bridge-side DHCP client gate

`tools/t2-dhcp-lease-check.sh` attached a disposable namespace and veth to each `br-lan`, ran BusyBox `udhcpc`, recorded the bound lease, and removed the namespace and veth. A 40-second router-local cleanup timer covered interrupted sessions. Root received `192.168.200.115` with router and server `192.168.200.1`; relay received `192.168.200.137` with router and server `192.168.200.2`. Both are inside their own ranges and neither occupies `.1` or `.2`. Each client saw a 43,200-second lease and the scripts printed `cleanup=pass`. Final readback found no test namespace or veth, unchanged management/radio route selection, the same boot IDs, and relay `wpa_state=COMPLETED`. The temporary client interfaces are gone; the `.115` and `.137` lease rows remain in dnsmasq until normal expiration.

This fixes duplicate IPv4 lease allocation risk for this two-node T2 deployment. It does not establish client forwarding, cross-node roaming, IPv6 address coordination, Wi-Fi capacity, or throughput. These were bridge-side synthetic DHCP clients, not physical Wi-Fi clients.

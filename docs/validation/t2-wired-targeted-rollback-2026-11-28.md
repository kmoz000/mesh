# Candidate21 wired-client targeted rollback: VM evidence and physical gate

The first live root `rehearse` used `/etc/init.d/network reload` in the rollback path and lost 399 consecutive 100 ms 6 GHz probes (39.9 s). The unchanged-state path was fixed separately. This change targets the **mutated** rollback path; it is not a wired failover qualification.

## Restore contract

- Snapshot the exact candidate21 binary and UCI/service files, eth0/eth1 identity, LAN IPv4 addresses, live addresses/routes, and daemon/DHCP running state. Require isolated, down eth1 and the observed baseline: root `br-lan` has `192.168.200.1/24` plus `10.98.98.1/30`; relay has only `192.168.200.1/24`.
- On runtime rollback, verify eth0 and eth1 identity and eth0 management, detach eth1 and the owned relay station, remove trial backhaul addresses, restore files atomically, restore only the trial LAN address and eth1 state. Preserve root `10.98.98.1/30` throughout. Do not call `network reload` or `wifi`.
- Restart DNS only for DHCP input or LAN address changes. Restart the daemon/AP only when their saved inputs changed. Preserve the no-op fast path.
- Unknown station identity and changed network UCI stay quarantined with the boot guard armed. The live bridge/IP/files are restored, but netifd's in-memory view may still describe the trial. The S14 boot hook verifies a new boot ID and restores files before network starts, then disarms. Same-boot use of boot mode is rejected.

## VM evidence

Run `sh tools/t2-wired-client-guard-v2-vm-lab.sh <exact candidate21 ARM64 archive>` in a disposable OpenWrt ARM64 VM. The test uses a namespace with eth0, eth1, a relay backhaul station, and a permanent AP port on `br-lan`. Its root baseline carries both LAN and backhaul addresses. It checks no-op, changed root UCI/bridge, changed root LAN address while retaining the backhaul address, network UCI quarantine, owned relay station deletion, simultaneous uplink loop, duplicate backhaul address, early boot restoration, unknown station quarantine, and watchdog expiry. The service stubs record calls and assert no global network reload.

VM success proves command ordering and fail-closed states under this simulated topology. It does not prove QSDK netifd/hostapd behavior, radio continuity, or a five-second client failover.

## Physical proof required before release

1. On a root with independent eth0 management and an attached test client, verify baseline file hashes, radio/hostapd/daemon PIDs, addresses/routes, and 100 ms external client probes. Keep the tested wired path isolated until the guard is armed.
2. First use an ephemeral-only trial without changing `/etc/config/network`: temporarily remove relay's duplicate `192.168.200.1/24`, stop relay DHCP, and bridge the guarded wired uplink. Root retains its LAN IP and DHCP service. Monitor both nodes continuously for duplicate LAN IP/DHCP, dual uplinks, client traffic, eth0 management, radio/hostapd PIDs, and QSDK netifd `ubus` state. Abort to guard rollback on any duplicate or management loss. This avoids an intentionally changed netifd configuration, though netifd/procd can still reapply stock settings on events.
3. Separately, on a root with independent eth0 management and an attached test client, run a bounded UCI mutation trial to test the quarantine path. Change LAN UCI/address and bridge eth1, then invoke rollback. Capture per-probe loss, packet traces, service call log, hostapd PIDs, and QSDK netifd `ubus` status before/after. Require no global reload, restoration of files/live bridge/IP/DHCP, eth0 continuity, and an armed quarantine until reboot if network UCI changed.
4. Reboot under the boot hook, then verify netifd state matches restored UCI, the boot guard disarmed, radio/hostapd recovered, and no trial address/interface remains. Repeat on relay with owned wmbhsta1 and verify no dual bridge or duplicate 10.98.98.2/30.
5. After the actual root eth1 ↔ relay eth1 cable and a wired client on relay eth5 are connected, run the qualification gate's ten external 100 ms failover trials, including loss and recovery, LAN IP/DHCP uniqueness, MLO survivors, and sustained traffic. Do not claim five-second failover from this VM or a no-client rehearsal.

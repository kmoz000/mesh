# Candidate21 T2 wired/client qualification readiness

**Not ready for a physical wired-failover acceptance run.** Candidate21 proved
direct relay-to-root four-address 5 GHz IP transport (300/300 at 100 ms) with
Multi-AP signaling. That test used a temporary `wmbhsta1` and an isolated
`10.99.99.0/30` pair; it did not attach a downstream client or exercise the
uplink selector. See [the captured trial](t2-candidate21-multiap-trial-2026-11-27.md).

## Read-only state after the trial

Both routers' `eth1` interfaces are administratively down, so current physical
carrier cannot be inferred. An earlier guarded `eth1` up check reported no
carrier on both. Relay `eth5` is down with `carrier=0` in `br-wired`, so no
client is currently detected there. Both `br-lan` interfaces use
`192.168.200.1`. Relay runs candidate20 with a 6 GHz routed station, MLO
settings, `backhaul_4addr=0`, and `uplink_failover=0`; root runs candidate21
with the opt-in 5 GHz Multi-AP setting restored off. Relay wifi1 is back at
116/80 while root's 5 GHz AP is 149/80. Independent `eth0` management and
the 6 GHz station remain up.

## Physical prerequisites

1. Connect root `eth1` directly to relay `eth1`; connect a separate test
   client to relay `eth5`. Keep both `eth0` management links connected.
   Bring only the dedicated test ports up under a local rollback guard, then
   confirm `carrier=1` on both `eth1` ports and relay `eth5` before changing
   bridge membership. A root `eth5` port is in `br-service` and must not be
   repurposed.
2. Give relay `br-lan` a unique management address, disable relay LAN DHCP,
   and make relay `eth5` the downstream client port. Verify that the client
   receives an address and default gateway from **root** DHCP. Root and relay
   cannot retain the same `192.168.200.1` address on a joined bridge.
3. Install the exact tested candidate21 daemon/service on the relay under a
   timer and boot rollback guard. Configure the 5 GHz single-link station
   with `backhaul_4addr=1` and `backhaul_multi_ap=1`, align relay wifi1 to
   root's 149/80 AP, and verify association plus `4addr: on`. Preserve the
   original 6 GHz/Ethernet recovery paths until the bridged path is proven.
4. Enable root 5 GHz `root_fallback_ap_wds=1` and
   `root_fallback_ap_multi_ap=1` under its own AP rollback guard. Verify the
   rendered `wds_sta=1`, `wds_bridge=br-lan`, and `multi_ap=1` directives and
   root hostapd authorization. Test actual client forwarding before faulting
   wired.

## Guard adaptation required before any bridged trial

The existing [`t2-wired-trial-guard.sh`](../../tools/t2-wired-trial-guard.sh)
was written for `wmbhsta0`. Its relay rollback detaches only `eth1` and
`wmbhsta0`; it would leave candidate21's dedicated `wmbhsta1` attached to
`br-lan` if that station were selected. Do not use that helper unchanged for
this topology. A revised
[`t2-wired-client-guard-v2.sh`](../../tools/t2-wired-client-guard-v2.sh)
has passed a disposable OpenWrt ARM64 VM rollback rehearsal, including a
detached timer and simulated boot restore; it has not been installed or run
on the T2s. Its [evidence and limits](t2-candidate21-wired-guard-v2-2026-11-28.md)
must be reviewed before a no-client device rehearsal. A production trial guard must snapshot the exact UCI files,
port masters, addresses, DHCP state, daemon binaries/services, radio channel,
and boot IDs; restore them after SSH loss or reboot; and detach **both**
`wmbhsta1` and `eth1` before restoring the relay bridge. It must also remove
the temporary station, restore relay wifi1 to 116/80, and restore root
Multi-AP settings and AP state. Verify this rollback in a disposable VM and
with a no-client, no-fault device rehearsal before the acceptance run.

## Acceptance observations

Run a 100 ms probe **from the physical client** to root `192.168.200.1` and
to an endpoint beyond root. Capture client DHCP, the client MAC on both sides
of the four-address bridge, and relay bridge membership every 100 ms. Confirm
only one of `eth1` and `wmbhsta1` belongs to relay `br-lan` at a time. Then
perform at least ten physical cable-loss/restoration cycles, recording event
markers, every probe result, failover/restore time, packet loss, and any dual
attachment. The existing
[`t2-wired-trial-analyze.py`](../../tools/t2-wired-trial-analyze.py) can check
the trace format, but cannot establish physical cable pulls, DHCP forwarding,
or client clock synchronization. Stable release remains unqualified until
these observations and the other [T2 gates](t2-qualification-gates.md) pass.

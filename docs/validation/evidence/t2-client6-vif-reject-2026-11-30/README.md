# Same-PHY independent 6 GHz client preflight, 2026-11-30

Outcome: **driver VIF creation rejected; no second client or throughput result**.
This was a bounded attempt to add one ordinary 3-address managed station to
relay `.39` phy3 on its existing 6595 MHz/160 MHz WPA3-SAE channel. Root `.38`
retained its existing AP and incumbent station, adding only a rollback-guarded
private `198.18.96.1/30` service address and listener. Neither node changed
channel, width, power, AP configuration or persistent settings.

Relay read-only preflight found `wmbhsta0` associated to
`02:03:7f:12:dd:df` with SAE/PMF2 at 6595/160, a stable production
`10.98.98.2 → 10.98.98.1` route, no `csta6`, no `198.18.96.0/30` route,
and an advertised PHY combination allowing multiple managed interfaces on
one channel. The temporary root-owned 0700 guard and root-owned config
renderer passed exact SHA readback and read-only preflight. The renderer
would derive SAE from the active master key within a private 0600 file, but
was never invoked because VIF creation failed first.

The only relay RF command attempted was `iw phy phy3 interface add csta6 type
managed`. It returned `Invalid argument (-22)`. Kernel messages at uptime
341288.96–341289.02 show `mlme_ext_vap_create: failed to create a vap
object`, `VDEV MLME legacy obj creation failed`, and
`wlan_cfg80211_add_virtual_intf: Failed to create VAP`. The driver had
already chosen a distinct MAC `06:03:7f:12:1b:1b` for the requested VDEV;
the incumbent is `00:03:7f:12:1b:1b`. Therefore this rejection is not a
duplicate-MAC request. The precise internal resource/constraint is not
exposed by the driver messages. No explicit-MAC retry was made.

The local watchdog cleaned its state. Postcheck found no `csta6`, private
IP/route or derived credential file. The incumbent remained associated
on 6595/160 with its original source route, boot ID and wireless config
hash. Root removed its private address, listener and rules; its existing AP
and incumbent remained authorized. No private-client traffic was sent.

Reverse-direction readback found no existing enabled 6595/160 WPA3 AP on
relay phy3. `wifi2` is only a parent AP radio netdev: it has no SSID/BSS in
`iw dev` and no hostapd control socket. Thus root cannot join a preexisting
relay AP on this same channel. Relay's incumbent also already has 4addr off
(`wmesh.global.backhaul_4addr=0`, no bridge master), so a 4addr→3addr
transition is inapplicable and would put the production service at risk.

`receipt.txt` contains the raw error and postcheck; `phy-and-reverse.txt`
contains the advertised interface combination and live VIF inventory. This
result establishes only that a second managed VIF is unavailable in this
specific live QSDK configuration despite the advertised combination.

# Guarded router-as-client radio capacity plan

This is a **plan, not a live result**. The 19:04–19:08 UTC read-only inventory
found two still-running `wmeshd` processes at the prior boot IDs. Root `wmbh0`
and relay `wmbhsta0` remain the 6595 MHz/160 MHz backhaul. A second, separate
6 GHz radio (`phy4`) has a client AP `ath3` on each router: root at 5955 MHz,
160 MHz, and relay at 5955 MHz, 320 MHz. Root `phy4` advertises concurrent AP
and managed interfaces, but requires one channel and matching AP/STA beacon
intervals. This is a capability report, not proof that QSDK will admit a new
managed VIF while `ath3` stays up. The relay AP BSSID is
`02:03:7f:12:0a:0a`; both APs advertise `WPA-EAP-SHA256` with PMF required.
An AP configuration does not supply a client EAP identity or certificate.

This test would put a temporary, **unbridged** station on root `phy4` and
associate it to relay `ath3` while the existing rootward backhaul stays on
`phy3`. It could measure one over-air router-as-client AP path. It cannot
qualify consumer client goodput, roaming, automatic alternate-parent selection,
or a 320 MHz client claim. Record the actual negotiated width, NSS and MCS;
the root's active `phy4` AP is 160 MHz, so a 2–3.8 Gbit/s 320 MHz client target
is not a valid pass threshold for this setup.

## Hard preflight before any VIF or route write

1. Record exact boot ID, running daemon executable and SHA-256, firmware,
   `iw dev`/`iw phy phy4` inventory, both `ath3` BSSIDs, channel widths,
   station counts, root/relay AP and supplicant state, bridge membership,
   addresses, all route tables, and overlay routes. Require no active guard or
   other network trial. Confirm root `ath3` and relay `ath3` remain enabled and
   both management SSH routes and 6595 MHz source-bound radio traffic are
   healthy for at least 60 seconds.
2. Obtain a legitimate **dedicated test EAP identity and trust chain** for the
   relay `ath3` network, delivered to tmpfs with restrictive permissions and
   a known revocation path. Never copy AP-side key material or print secrets
   in logs. Confirm RADIUS reachability and exact BSSID/security/PMF support.
   If this identity is unavailable, abort the experiment before any mutation.
3. Confirm matching beacon intervals from actual AP readback or beacon IEs,
   not a hostapd default assumption. Confirm the root driver permits one
   managed VIF on `phy4` concurrent with the existing `ath3` AP at primary
   channel 1, and that a 160 MHz station can negotiate with the relay's
   320 MHz AP without moving root `ath3`. Abort if either AP must retune,
   stop, change security, or leave its existing bridge.
4. Require `198.18.88.0/30` absent from every address, route table, DHCP
   scope and connected peer. Require the relay `ath3` BSS to admit the test
   identity and no client-isolation setting that blocks AP-to-station replies.
   Check `198.18.88.1` and `.2` are unused. The test prefix is deliberately
   separate from management and the existing `192.168.200.0/24` path.
5. Confirm independent host reachability to **both** routers. The current
   host route for `10.255.255.38/.39` uses `wantastic0`, and direct host SSH
   to the Ethernet addresses was not previously proven. The experiment must
   therefore use a router-local persistent timer and early-boot cleanup on
   **both** devices, with host monitors treated as additional evidence. Do
   not reuse the `cameshd` rollout guard: it owns different files.

## Trial ownership and rollback contract

Build and fault-test a dedicated two-node guard before execution. It must
snapshot exact AP/bridge/route/daemon readbacks, write a persistent owner
token and a 180-second deadline before creating a VIF or address, and start a
detached local watcher with a verified PID. Its early boot hook must remove
only the owned temporary station, EAP files, route and addresses before the
normal network services start. A failed cleanup keeps the marker and retries.
The guard must verify file/interface/route ownership before deletion and
refuse foreign drift. Kill-SSH, restart, reboot, partial-association and
timer-expiry fault tests must show full restoration without taking down
`ath3`, `wmbh0`, `wmbhsta0`, `wantastic0` or the old daemon. The router has
`nohup` and `flock`, but no `setsid`; test its detached watcher on the actual
BusyBox firmware before the live trial.

After both guards are armed, add only `198.18.88.1/30` to relay `br-lan`.
Create a uniquely named managed VIF on root `phy4`, leave it out of every
bridge, authenticate only to the exact relay `ath3` BSSID, and assign only
`198.18.88.2/30` to that VIF. Add an exact host route to `.1` over the test
VIF if the kernel does not select its connected `/30`. Never change the
default route, policy rules, existing `192.168.200.0/24` route, DHCP, AP
channel/width, qdisc or daemon. Verify the root VIF's peer BSSID, EAP success,
PMF, radio, negotiated width and source route, plus relay authorized-station
readback and ARP/FDB location. Any mismatch triggers both local rollbacks.

## Traffic and acceptance record

Start existing-path 100 ms probes before association: root `br-lan` to relay
`.200.2`, relay `wmbhsta0` to root `.200.1`, and both overlay directions.
After exact test-path readback, run two 60-second, 600-packet probes with
`tools/t2-probe` bound to source **and** interface:

```sh
# Root on the new unbridged managed VIF (replace teststa0 with its exact name).
/tmp/t2-probe -source 198.18.88.2 -interface teststa0 -target 198.18.88.1 -interval 100ms -duration 60s -wait 1s -output /tmp/router-sta-root.json
# Relay return path through the AP's bridge interface.
/tmp/t2-probe -source 198.18.88.1 -interface br-lan -target 198.18.88.2 -interval 100ms -duration 60s -wait 1s -output /tmp/router-sta-relay.json
```

Require exact boot/source/interface/target, `sent=transmitted=received=600`,
`timing_valid=true`, zero scheduler misses and late replies, and no gap on
the pre-existing backhaul or overlay. Any management or existing-path loss
fails the trial even if the test path is fast. Run separate-direction TCP to
relay `iperf3 -s -B 198.18.88.1 -p 5217` from root with
`iperf3 -c 198.18.88.1 -B 198.18.88.2 -p 5217 -P 8 -t 20 -J` and a separate
`-R` run; keep the same concurrent probes. Record receiver goodput, sender
retransmits, p50/p95/p99 loaded latency, AP/STA PHY rate, width, NSS/MCS,
airtime/counter presence and CPU on both devices. A result is reported at its
negotiated capability and is **not** extrapolated to a 2×2 consumer client.

Explicitly disarm only after the test VIF, EAP process/files, two test IPs,
owned route, iperf child and guard markers are absent, the original AP/bridge
and routes match snapshot hashes, and the old backhaul and management probes
again pass. Preserve all raw JSON, AP readbacks, timing markers and a SHA-256
manifest. A failed predicate preserves the failure record and triggers
router-local rollback. This plan is not an instruction to run a VIF command
without the tested guard and credential preflight.

## Other available path

Root `wmbh1` is a separate **5 GHz** 5745 MHz/80 MHz SAE/PMF backhaul AP;
it is not a second 6 GHz backhaul AP. Relay `phy2` has `ath1` AP at 5580
MHz/80 MHz, and its advertised AP+managed combination allows only one channel.
There is no `wmbhsta1` on relay. A simultaneous relay STA to root `wmbh1`
would require retuning/stopping the relay client AP or driver multi-channel
behavior contrary to the readback. It is therefore not a safe immediate
alternate-parent trial. With two nodes there is also no alternate **node**
parent to qualify automatic parent switching.

## Isolated test SSID on the same primary channel

A second option uses a fresh local SAE credential and PMF on a temporary root AP VIF. The relay would use a temporary, unbridged managed VIF. This keeps production EAP identities and the current 6595 MHz backhaul separate from the test. The [read-only inventory](t2-spare-radio-preflight-2026-11-29.json) found both stock client APs enabled on primary 5955 MHz with zero associated stations and beacon interval 100 TU. The root AP operates at 160 MHz and the relay AP at 320 MHz. The root should retain its 160 MHz setting for the new BSS. Both phy4 drivers advertise one concurrent channel and require the station and AP beacon intervals to match. The interface counts leave room under the advertised combined limit of 17.

Repeat the inventory with `python3 tools/client-throughput/t2-spare-radio-preflight.py root@ROOT root@RELAY`. Existing SSH multiplex sockets can be passed with `--root-socket` and `--relay-socket`. Success means the observed parameters allow a guarded VIF admission experiment. Runtime admission, secondary-channel compatibility and association still require QSDK evidence.

The existing root crossband resume script owns retained MLO BSSes and the earlier 5 GHz station trial owns different VIFs and channels. A new root-local and relay-local cleanup guard must own the temporary VIF identities, private SAE file, separate hostapd/supplicant sockets, addresses and any transient process. The first live step after guard verification is create/delete admission on one device at a time, verifying that stock interfaces retain their BSSIDs, widths, channels and bridge membership. Only then start the isolated BSS at root's existing width and associate the relay station. A router acting as a client can qualify that radio path for throughput. Validating an inter-node client roam still requires a client and two distinct serving APs.

### Relay managed-VIF admission, 21:02 UTC

QSDK 5.4.213 reported feature mask 0x020482a5 on both relay PHYs. The target does not advertise MAC assignment at interface creation. The admission probe instead accepted the firmware-assigned MAC and requested kernel ownership by netlink socket. A separate router-local guardian subscribed to interface creation events before launching the bounded creator. The guardian verified the unicast creation reply, multicast event and sysfs identity. Its explicit-delete fallback checks name, ifindex, PHY and MAC before issuing a deletion by ifindex.

The initial random hex name failed with a QSDK unit-number error. A 15-character name with a decimal suffix produced a truncated name in the kernel log and failed verification. Both attempts ended with the original interface-set hash. With a shorter alphabetic nonce and decimal suffix, firmware created cstaeihelbno1 on relay phy4 with ifindex 146 and MAC 00:03:7f:12:0a:0a. All three identity readings agreed and the interface disappeared when the creating socket closed. Local and uploaded probe SHA-256 was 15200522f512bbf622074333d248113a506ac4034cfbd6c65d4c21fcb3051ef1. Both the temporary directory and VIF were absent after cleanup.

The assigned MAC also belongs to relay wifi3, the underlying radio netdev (flags 0x1343). The active relay ath3 BSSID differs by its locally administered bit, and a check across root netdevs found zero matches. The temporary station stayed down. Before association, establish a unique station MAC or verify the driver's on-air ownership of this shared parent address. The actual current backhaul passed 3/3 source-bound probes before and 5/5 after admission. The prior alternate Ethernet ping check from 192.168.24.252 to 192.168.24.250 received 0/2. A subsequent [Ethernet SSH test](t2-peer-ethernet-ssh-2026-11-29.md) authenticated both routers twice in each direction. Reaching the first router from the host still depends on the overlay. [Relay trial output](t2-relay-spare-vif-admission-2026-11-29.txt)

### Root AP-VIF admission, 21:04 UTC

The root spare PHY admitted an AP VIF while its stock ath3 remained enabled at 5955 MHz/160 MHz. The kernel reply, independent multicast event and sysfs all identified capepnojdch1, phy4, ifindex 67 and MAC 02:03:7f:12:43:45. The VIF was administratively down. Closing the creator's socket removed it. A post-test inventory across both routers found zero other netdevs using that address. The uploaded probe SHA-256 was b185ade9b014f5ebdce249936ffc5b22b2d959c3c6fa46b737341211e395c461.

Root retained the same interface-set hash and daemon PID. The relay remained authorized on the incumbent backhaul. Source-bound probes passed 3/3 before and 5/5 after, and the retained MLD parent remained unbridged. The trial directory was removed from tmpfs. The next stage needs a stand-alone, unbridged SAE test BSS and a verified unique relay station address before association. [Root trial output](t2-root-spare-vif-admission-2026-11-29.txt)

### Isolated relay station MAC, 21:07 UTC

A repeat relay admission received the shared radio MAC on ifindex 147. While the new VIF remained down, RTM_NEWLINK changed its address to 02:b8:de:a8:56:ac. A pre-test inventory on both devices found that address unused. A concurrent observer read the original wifi3 and ath3 addresses twice while the temporary VIF was present. The guardian bound both permitted MACs to the same name, ifindex and PHY. Socket closure removed the VIF. The original interface hash, daemon PID and stock AP status matched after the run. Source-bound backhaul probes passed 3/3 before and 5/5 after. The target helper SHA-256 was 3c5fd6284efba39a365a4c5d949e5d153cc5b27a0d7c352ddd1978f3715f9762. [Relay MAC trial output](t2-relay-spare-vif-mac-2026-11-29.txt)

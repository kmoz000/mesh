# Authenticated Liveness and Application-Aware Rate Selection in an Open Wi-Fi Mesh Control Plane

The WantasticMesh Project

Technical report · revised 30 November 2026

*Independent open-source work, licensed under GPL-3.0. No institutional affiliation or vendor endorsement is implied.*

## Abstract

A mesh controller must distinguish a peer that answers authenticated challenges from a path that can carry an application's traffic. We describe cameshd (WantasticMesh), an open-source control plane that dates liveness by the controller's challenge issue time and evaluates link changes against the observations a radio actually supplies. We retain the original three-node protocol and radio experiments and report additional controlled trials on one physical router pair. On a 160 MHz Wi-Fi 7 link, separate 30-second transfers repeatedly delivered 2.077–2.098 Gbit/s with loaded ICMP p95 below 9 ms. With a new TCP connection and 1 KiB echo every 100 ms during reverse bulk traffic, a paired receive-steering and pacing treatment delivered 2.096 Gbit/s twice, but transaction p95 rose above the 10 ms objective in both windows. A bounded rate search qualified 1.073 Gbit/s twice at 9.58 and 9.28 ms. A frozen congestion advisory warned before six of nine controlled 5 GHz slowdowns. On a separate 6 GHz holdout, a challenger reduced quiet-window warnings from 14/83 to 10/83, then missed all nine events in the earlier 5 GHz replay. These measurements support workload-specific operating points, scoped model use, and explicit abstention when evidence is missing.

## 1 Introduction

A Wi-Fi mesh is two systems. One moves frames: radios associate, encrypt and forward. The other decides: which node is alive, which link is weak, which channel a radio should use, and what to do when a node disappears. On commodity routers the first system is good and getting better; a tri-band Wi-Fi 7 router can hold a multi-gigabit link between two nodes on 6 GHz [13]. The second system is usually a vendor daemon whose state cannot be inspected and whose timing cannot be changed.

This matters most when something fails. An operator who sees a mesh take a minute to recover cannot tell whether the delay was detection, decision or radio re-association, and so cannot fix it. Community mesh work showed two decades ago that the control plane's view of link quality, not the radios, bounds what a mesh can deliver [1, 6]. The same holds for failures: recovery cannot start before detection, and detection is a control-plane property.

WantasticMesh is a control plane built to be small enough to read and safe enough to add to a production router. It does not replace the radio stack and does not forward packets. It runs as a single static Go binary beside the vendor stack, talks to the radios through the standard Linux `nl80211` and `hostapd`/`wpa_supplicant` control interfaces, and never edits the router's wireless configuration.

This paper makes four contributions:

1. A control protocol in which **identity and liveness are dated by the controller's own challenges**. A boot is trusted only after an authenticated Announce echoes a fresh controller cookie, and every later sign of life names a challenge and counts only from that challenge's issue time, so recorded and delayed traffic gain the sender nothing (Section 3.3).
2. **Stateless verification of restarts**: an unproven boot is answered with a cookie and nothing is remembered, so recorded announces cannot exhaust, displace or misdirect the controller (Section 3.3), and a **key schedule with forward secrecy for telemetry**: reports and acknowledgements are sealed under a session key that mixes an ephemeral X25519 exchange into a per-node long-term key, so a key that leaks later does not open reports recorded earlier (Section 3.4).
3. A **failure detector that separates loss from death**: an unanswered query is retried every 0.5 s and then with exponential backoff to 6 s, an unacknowledged report is backed by an early announcement, a superseded challenge stays answerable so slow links are not penalized, and any authentic announcement restarts the fast retries (Section 3.5).
4. **Two reproducible three-node testbeds**: 24 pass/fail cases over emulated links (formation, failure, restart, partition, loss, delay, impostors, replay, late delivery, a two-hop relay) and 13 over simulated 6 GHz radios with real `hostapd` and `wpa_supplicant` (formation, telemetry, and repair after access-point, station, daemon and node faults), together with hardware evidence for the backhaul (Section 5).

The new evaluation adds a receiver- and deadline-based comparison of operating points and an assessment of a frozen congestion advisory against independently collected service outcomes (Sections 5.10–5.12). We also report what the evaluation does not establish. The simulated radios share an ideal medium, so recovery times exclude everything a real channel adds. Hardware evidence covers one two-node link. Section 6 lists these limits.

## 2 Background and Related Work

**Wireless mesh routing.** Roofnet demonstrated an unplanned 802.11 mesh at city scale and found that link-quality measurement dominated performance [1]; the ETX metric came from the same effort [6]. Multi-radio routing extended the idea to nodes with several radios [8]. Routing protocols such as OLSR [3], B.A.T.M.A.N. [16] and Babel [4], and the 802.11s amendment with its HWMP protocol [11], decide paths inside the mesh. cameshd supervises nodes and links alongside the platform's forwarding plane. The baseline authenticates telemetry and requests repairs. Qualified candidate paths can additionally supervise a narrow route or propose a station parent after independent service checks.

**Vendor mesh control.** Wi-Fi EasyMesh [18, 22] standardizes a controller and agents over IEEE 1905.1 [12] and is what QSDK routers ship. It targets multi-vendor interoperability and client steering, and its specification defines backhaul switchover design targets of under 5 s for Ethernet, under 10 s for dedicated 5 GHz Wi-Fi, and under 15 s for multi-hop routes. In enterprise deployments, Cisco's Catalyst 9800 controller [21] documents mesh convergence times of 21 s in its Standard profile and 4 s in its Very Fast profile, depending on the uplink-failure timer and the number of candidate parents. No independent published benchmark of EasyMesh backhaul throughput or controlled recovery time under a stated methodology was found in the literature at the time of writing; the figures above are specification targets and vendor documentation, not measured results from a common testbed. WantasticMesh is not an EasyMesh implementation and does not claim interoperability; it is a separately authenticated overlay that can run beside an EasyMesh stack and observe the same radios. Section 5.9 compares the convergence targets above with the times measured in this paper.

**Failure detection.** Chandra and Toueg showed that a failure detector can only trade speed for accuracy [2]. SWIM [5] separates suspicion from confirmation and probes suspected members before declaring them dead; the φ accrual detector [10] adapts its threshold to observed arrival times. Our detector is deliberately simpler because the topology is a star of agents around one controller: periodic announcements bound detection time, and fast challenge retries keep accuracy under loss.

**Authenticated channels.** WireGuard [7] and the Noise framework [17] establish that a small, fixed cryptographic construction is easier to get right than a negotiated one. We follow that approach: one AEAD (AES-256-GCM [9]), one curve (X25519 [15]), no negotiation. The backhaul itself is protected independently by WPA3-SAE [19].

## 3 Design

### 3.1 Goals and threat model

The design has four goals. **G1, fast and accurate detection:** a dead node is noticed within a configured silence threshold, and packet loss alone does not make a live node look dead. **G2, no trust without freshness:** nothing an attacker can record or replay changes the controller's view. **G3, bounded resources:** memory and per-datagram work are fixed, because the daemon shares a router with the data path. **G4, additive deployment:** installing or removing the daemon leaves the production wireless configuration untouched.

The attacker can read, drop, delay, reorder and replay any control datagram, and can inject datagrams from any address. The attacker may later obtain a node's long-term control key. We do not defend against a node that holds a valid key and lies about its own measurements, nor against exhaustion of the controller by flooding; Section 6 returns to both.

### 3.2 Architecture

One node is the controller, normally the root that owns the uplink. Every other node runs an agent (Figure 1). The agent gathers its radios' band, channel and width, its measured links with signal strength, and an optional GPS position. The controller assembles these into a last-known-good graph that survives silence: a node that stops reporting is flagged stale, not deleted, so its last state is available for repair.

<figure class="wide"><img src="fig/architecture.svg" alt="Three routers, each running a wmeshd process above the standard radio interfaces and the vendor Wi-Fi stack. Control messages flow between the wmeshd processes; the backhaul links join the vendor stacks." width="640"><figcaption><b>Figure 1.</b> WantasticMesh runs beside the vendor radio stack. The controller and agents exchange authenticated control datagrams (dashed); frames are carried by the platform's own backhaul (solid). The daemon reads and acts on radios only through standard Linux interfaces.</figcaption></figure>

Each time it publishes the graph the controller runs a coordination engine over it. It emits per-node heal directives (a silent node, a missing backhaul link, a backhaul weaker than −75 dBm) and channel moves that reduce co-channel interference while leaving backhaul radios alone. Each agent also runs a local backhaul manager that checks its own station link every 2 s and re-forms it if it has dropped, so basic repair does not depend on the controller being reachable (Section 3.6).

Agents find the controller without configuration by announcing to a link-local IPv6 multicast group; the controller learns an agent's address from an accepted Report and the agent learns the controller's from its Query. On routed backhauls, where multicast does not reach, an agent is given the controller's address.

### 3.3 The challenge-bound exchange

<figure><img src="fig/exchange.svg" alt="Sequence diagram: the agent sends Announce, the controller replies with Query carrying a challenge, the agent sends Report echoing the challenge, the controller sends Ack." width="320"><figcaption><b>Figure 2.</b> An authenticated cookie-echo Announce pins a new boot. For the pinned boot, a Report consumes a fresh challenge and supplies telemetry. An authenticated advancing Announce can refresh liveness to the issue time of a remembered challenge.</figcaption></figure>

A datagram is a 72-byte cleartext header followed by an encrypted body and a 16-byte tag, at most 1,200 bytes in total. The header carries, among other fields, the wire version, message type, network identifier, sender node identifier, a random per-process *boot* identifier, a 16-byte exchange identifier, a sequence number and a key identifier. The whole header is authenticated as associated data.

There are four messages (Figure 2). An agent sends an **Announce** every 2 s. The controller answers with a **Query** containing a fresh random challenge. The agent returns a **Report** that echoes the challenge and carries its telemetry. The controller confirms with an **Ack**.

The rule that gives the protocol its name is that *every claim is dated by a challenge*. The controller remembers the last eight challenges it issued to an agent. Each can be answered by one Report, and a Report also spends every challenge issued before the one it answers, so the stored telemetry never moves backwards. The controller accepts a Report only for an already pinned boot. The accepted response proves the agent was alive after that challenge was issued. The controller therefore advances the agent's liveness to the challenge's issue time, not to the Report's arrival time. After that:

- An Announce under the pinned boot must advance the sequence, so one the controller has already seen is dropped. It carries, in its exchange field, the newest challenge the agent has answered. If the controller still remembers issuing that challenge, the Announce advances liveness to that issue time. If not, the Announce dates nothing and only prompts a Query.
- An Announce under any other boot is a hint, whether it comes from a restarted agent or from a recording, and the controller keeps no state for it. It answers the source with a *probe*: a Query whose challenge is a cookie, a keyed hash over the agent, the boot, the public key it announced and the time of issue, under a secret that exists only in the running controller. An agent that receives a probe announces again at once, echoing the cookie. That Announce is the proof: it shows a holder of the agent's key, running that boot, heard the controller within the cookie's 15 s life. The controller pins the boot if the cookie was issued after the last moment the previously pinned boot is known to have been alive, and from then on exchanges Queries and Reports with it. A genuine restart is verified in one round trip, and until it is, the new boot announces every 0.5 s instead of every 2 s, up to eight times, so that a lost datagram costs half a second.
- The controller remembers the last eight boots an agent has left and never accepts them again while it runs.

Because nothing is stored for an unproven boot, a flood of recorded Announces has nothing to exhaust, displace or misdirect; each costs the controller one keyed hash and one reply. And because a cookie is bound to the boot and its public key, it is useless to any other boot or to an attacker without the key.

Dating by issue time is what defeats an attacker who can delay traffic as well as replay it. A datagram held back and released after its sender died is authentic and in order, and it is accepted, but the challenge it names is as old as the moment it was really sent, so the node's silence is still counted from then. Arrival time never counts.

The same reasoning protects agents from recorded controller traffic. A Query names the agent's boot and the newest agent sequence the controller has authenticated; the agent answers only if that is its current boot and a recent sequence. An Ack names the boot and sequence of the Report it acknowledges, and is accepted once.

Only an accepted Report changes the address the controller holds for an agent. When an agent is not answering at that address and an authentic Announce arrives from another one, the controller sends a Query there; if the agent really has moved, its Report moves the entry. A probe goes only to the source of the Announce that drew it. An attacker who releases a held Announce can therefore draw one Query its way, but cannot move the address the periodic exchange uses.

### 3.4 Keys and forward secrecy

Each agent has its own random 32-byte control key, shared only with the controller. Compromise of one leaf therefore discloses no other leaf's key. All subkeys are derived with HMAC-SHA-256 under distinct labels and are bound to the sender's boot and to the direction of travel, so the two directions never share a keystream and a restart never reuses a nonce. The codec refuses to seal a sequence number twice under one key.

Announce and Query carry only handshake material and are sealed under a subkey of the control key. Each also carries an ephemeral X25519 public key that lives only in process memory. Report and Ack are sealed under a *session* key that mixes the X25519 shared secret with the control key and both boots. A control key that leaks later does not open reports recorded earlier, and an attacker who records a Report cannot use it with the control key alone. Forward secrecy is per process lifetime, not per message.

The controller accepts two keys per agent at once, selected by key identifier, so a key is rotated by adding the new key, moving the leaf, and removing the old one, with no gap. Every header advertises the sender's highest supported wire version under authentication, so a future format can be adopted once both ends support it.

### 3.5 Failure detection and repair

Detection speed is set by one parameter, the stale threshold *T*: a node silent for longer than *T* is flagged. The default is 30 s; the evaluation uses 6 s to stress accuracy. The controller schedules on a 0.5 s grain, so a dead node is flagged between *T* and *T* + 0.5 s after the last moment it proved it was alive, and the view is published at the next 0.5 s tick after any membership change.

Accuracy under loss comes from having two carriers of liveness and from retrying quickly. An agent announces every 2 s, by multicast on each interface and by unicast to the controller it knows. The Query/Report exchange runs every 2 s and costs a round trip. Liveness needs a round trip: a challenge out, and its echo back in a Report or an Announce. If a Query goes unanswered the controller re-queries every 0.5 s four times and then backs off exponentially [14] to one Query every 6 s. On the agent's side, a Report that is not acknowledged within 0.4 s is followed by one early Announce, which echoes the same challenge and so carries the same proof one datagram later. An Announce that echoes a remembered challenge shows the agent is hearing the controller, so it resets the backoff. One that echoes nothing the controller remembers comes from a node that has been out of reach, and draws a Query at once, so a node behind a healed link does not wait out the backoff its silence earned. A node whose reports are being lost is thus re-queried about as often as it announces, while a dead node, which announces nothing, costs the controller one datagram every 6 s.

Re-querying must not penalize a link that is slow instead of lossy, where the Report for the first Query arrives after later ones were issued. Because the last eight challenges stay answerable, a Report up to several seconds late is still accepted, once.

When a node is flagged, the coordination engine emits a rejoin directive for it and the view shows it as stale with its last-known state. When it returns, one accepted Report, or an Announce that echoes a challenge issued within the threshold, clears the flag and the directive.

### 3.6 Radio actions and link repair

The daemon creates backhaul station interfaces at run time through `nl80211` and configures WPA3-SAE with protected management frames through the supplicant control socket; it never writes the router's wireless configuration and never reloads Wi-Fi. An interface the platform created is observed and never removed.

The backhaul manager verifies its link every 2 s. When the link is down but the supplicant is visibly reconnecting (scanning, authenticating, associating or in the key handshake), it is left to finish for up to 8 s, because a supplicant that still holds the network usually recovers faster than a rebuild. Otherwise, or if the interface or the supplicant itself has gone, the manager tears the interface down and forms it again at once: create, hand to the supplicant, authenticate, associate. Attempts that fail back off from 2 s to 16 s. Each change of link state triggers an immediate refresh of radio telemetry, so the controller sees the new channel in the next report.

Where the radios share a multi-link wiphy (802.11be MLO), the manager prefers one association that spans several radios and keeps the single-radio link as its fallback. It creates one multi-link device and one station link per radio, and adds each link to the supplicant with its scan pinned to that link's own channel. A multi-link station that has fallen idle is not revived by a reconnect request on the reference platform, only by being removed from the supplicant and added again, so the manager does exactly that, and only after the station has been idle for 3 s: the supplicant's own rejoin is faster and passes through moments that look idle. Two failed joins in a row send the station back to its single link for two minutes; it returns to the multi-link network once a scan from the single link sees it on the air. The manager removes its own single-link station before creating links, and it never deletes the multi-link device, for reasons given in Section 5.7.

Channel, width and power changes are transactions: capability check, validation of channel, width and power, readback, and, where a change could cut the node's only backhaul, persisted rollback state and a watchdog that reverts an unconfirmed change. The tree also contains code to form a WPA3-SAE-secured 802.11s mesh-point interface; it is not yet wired into the daemon and is unused on the reference device, whose driver does not offer mesh-point mode.

### 3.7 Capability, freshness and service budgets

**Time at the controller.** For peer <i>i</i>, let <i>Qᵢ</i> contain challenges authenticated for the current boot under the exchange rules in Section 3.3. Let <i>s(q)</i> be the controller's monotonic issue time for challenge <i>q</i>. For a qualifying response or authenticated echo of a remembered challenge, update <i>Lᵢ ← max(Lᵢ, s(q))</i>. A boot that has yet to prove possession of its key has no authenticated <i>Lᵢ</i>. For a pinned boot the silence age is <i>Aᵢ(t) = t − Lᵢ</i>. A message delayed in transit increases its age at receipt. Releasing it cannot assign a newer issue time. A local failure detector compares that age with its configured threshold. It does not infer payload delivery or endpoint queueing from an authenticated response.

**Feasible actions.** Treat each observed radio, PHY, interface and peer relationship as an identity with a sampling time. Form the candidate set from supported bands, widths, operating channels, roles and owned interfaces. A one-radio node may have to retain its current channel for every co-located AP. A multi-link node additionally needs evidence about each member and the retained parent. Absence of a supported transaction, independent management path where required, usable counters, or rollback ownership removes the corresponding action. Read-only observations and deterministic forwarding can continue. The same test applies when a Wi-Fi 6 station supplies one link and when a Wi-Fi 7 peer advertises several. Physical performance in this report comes from one Wi-Fi 7 pair.

**Directional airtime.** For a matched observation interval, let <i>bₜ,bᵣ</i> be nonnegative transmitted and received payload bytes at one endpoint, and <i>rₜ,rᵣ</i> its corresponding PHY rates in bit/s. If measured airtime is unavailable, an estimate of transmission time is <i>τ = 8bₜ/rₜ + 8bᵣ/rᵣ</i> seconds. The traffic-weighted rate is <i>r̂ = 8(bₜ + bᵣ)/τ</i>. A direction with zero bytes contributes zero time. A positive byte count needs an available positive rate. With no useful interval the estimate has no evidentiary value. This harmonic average estimates serialization on the observed traffic mix. MAC overhead, contention, aggregation, retries, endpoint scheduling and TCP flow control affect the achieved payload rate. Prefer direct airtime evidence when available.

**Service-qualified operation.** For an offer or profile <i>p</i>, direction <i>d</i> and repeat <i>k</i>, let <i>g(p,d,k) = 8B/Δt</i> be receiver payload bytes divided by the common transfer time, in bit/s. Measure application transaction time from the start of each scheduled connect through receipt of its complete echo. Count each unanswered attempt against its deadline. The all-attempt p95 is the smallest time by which at least 95% of scheduled attempts completed. If fewer than 95% finish by the observation deadline, the result is a lower bound above that deadline. Excluding timeouts would bias the percentile toward successful transactions.

A repeat qualifies if it meets the chosen minimum goodput, maximum p95, completion fraction and retransmission budget on a verified source and destination. For a fixed workload and direction, define <i>G(p,d) = minₖ g(p,d,k)</i> across the required repeats. Among qualified observed profiles, select the one with greatest repeatable goodput. Require a measured gain before replacing a qualifying baseline. A missing repeat or incomplete measurement leaves that profile unqualified. The objective distinguishes solo-direction traffic, simultaneous bidirectional traffic and the application's request pattern. Section 5.11 gives one bounded search and its unresolved interval. Figure 7 shows how the liveness, capability and service checks fit together.

## 4 Implementation

WantasticMesh is about 18,500 lines of Go with no cgo and no module dependencies outside the standard library, plus about 8,800 lines of tests (360 tests, 22 benchmarks and one fuzz target). Two kernel modules (about 740 lines of C, GPL-2.0) provide an optional fast-path EtherType handler and a genetlink control family; they require the QSDK kernel headers to build and are not needed for normal operation. The daemon cross-compiles to a static Linux/AArch64 binary of roughly 3.0 MB stripped. Netlink, the `hostapd` and supplicant control protocols, and IEEE 1905 topology parsing are implemented directly, so the binary needs no vendor SDK, sysroot or shared library on the device. It runs two platform tools where the standard interfaces fall short: the vendor's power-save utility, and the platform's `iw` to create multi-link interfaces.

Since revision 0.5 the daemon has gained four subsystems that replace its dependence on vendor primitives with direct, dependency-free implementations:

- **nl80211 event subscription.** An `EventListener` opens a dedicated generic-netlink socket, resolves the nl80211 family's multicast groups from the `CTRL_ATTR_MCAST_GROUPS` response, and subscribes via `NETLINK_ADD_MEMBERSHIP` to the `mlme`, `scan` and `regulatory` groups. Each received event is parsed into a typed `Event` carrying the nl80211 command, interface index, source MAC and frequency. The listener exposes its file descriptor for the daemon's ppoll loop.

- **hostapd event listener.** A persistent `Listener` ATTACHes to a hostapd control socket and dispatches typed events (station connect/disconnect, CSA-finished with frequency and channel, DFS radar/CAC/NOP) through an `EventHandler` interface. It drains events stashed by concurrent control requests and exposes its file descriptor for ppoll.

- **Vendor IE injection.** A `vendorie` package builds, parses and hex-encodes a 19-byte WantasticMesh Information Element (OUI `03:57:4D`, type `0x01`) carrying the node's role, network identity, protocol version and capability flags. `Inject` and `Clear` write the IE into beacons through `hostapd`'s `SET vendor_elements` command followed by `UPDATE_BEACON`.

- **802.11v BSS Transition Management.** A `steering` package constructs `BSS_TM_REQ` commands for hostapd, with the target BSS's BSSID, operating class (derived from frequency and width) and channel, an optional disassociation timer, and abridged-bit support. The command is sent through the same hostapd control interface. A raw 802.11v BTM Request action frame builder (`BTMFrame`) and `SteerRaw` path via `NL80211_CMD_FRAME` provide a hostapd-independent alternative for mesh-point interfaces.

Additionally, the transport and control layers gained four further subsystems:

- **NL80211_CMD_FRAME.** `SendFrame` transmits raw 802.11 management frames via the nl80211 `CMD_FRAME` command (59). `RegisterFrame` subscribes to specific frame subtypes. These enable direct frame injection and reception without hostapd for mesh-point interfaces.

- **TPACKET_V3 mmap ring.** A zero-copy AF_PACKET transport (`Ring`) using the kernel's TPACKET_V3 ring buffer. The ring is memory-mapped for frame delivery without socket-layer copies, with a 10 ms retire timeout for block handoff. Pure Go implementation using raw syscalls.

- **QCA vendor commands.** `VendorCmd` wraps `NL80211_CMD_VENDOR` (103) for sending QCA vendor-specific requests (OUI `0x001374`). Known subcmd IDs for station info, channel parameters, and device stats are exported as constants.

- **WMESH genetlink client.** A `wmeshgenl` package resolves the custom WMESH genetlink family, subscribes to its `events` multicast group, and receives `FRAME_RX` and `IFACE_EVENT` notifications from the kernel module. `SendFrame` injects frames through the kernel module's fast path.

Two optional kernel modules (`kernel/wmesh_ethertype/`, `kernel/wmesh_genl/`) provide the kernel-side counterparts: an EtherType 0x88B5 protocol handler with `/dev/wmesh` character device, and the WMESH genetlink family with interface and frame-RX event multicast. Both include OpenWrt package definitions. They require QSDK kernel headers and are not needed for normal operation.

The hot-path functions in these packages are benchmarked on each build (Apple M1, Go 1.23, `darwin/arm64`; production target is `linux/arm64` on IPQ9574):

| Function | ns/op | B/op | allocs/op |
|---|---:|---:|---:|
| `vendorie.Build` | 8.9 | 24 | 1 |
| `vendorie.Parse` | 2.7 | 0 | 0 |
| `vendorie.Hex` | 27 | 48 | 1 |
| `vendorie.Build`+`Hex` | 38 | 72 | 2 |
| `hostapd.ParseStaEvent` | 29 | 0 | 0 |
| `hostapd.ParseCSAEvent` | 80 | 64 | 1 |
| `hostapd.ParseDFSEvent` | 148 | 112 | 1 |
| `steering.Command` | 95 | 416 | 2 |
| `nl80211.parseEvent` | 13 | 0 | 0 |
| `nl80211.parseMcastGroups` | 133 | 189 | 6 |
| `wmproto.Encode` (AES-256-GCM, 2 radios + 3 links) | 134 | 0 | 0 |
| `wmproto.Decode` (AES-256-GCM, 2 radios + 3 links) | 143 | 0 | 0 |

All event parsers (`ParseStaEvent`, `parseEvent`), `vendorie.Parse`, and the protocol codec (`Encode`/`Decode` with AES-256-GCM) are zero-allocation. The vendor IE build-and-hex cycle completes in under 40 ns with two allocations. `parseMcastGroups` (6 allocations) runs once at startup.

State is bounded by construction. The controller holds at most 128 agents in fixed arrays; a report carries at most 8 radios and 32 links, and counts are checked before decoding. The codec's encode and decode paths do not allocate. Each daemon's protocol loop is single-threaded over its sockets and a timer; backhaul formation, which blocks for seconds, runs on one worker.

The installer (`get.sh`) is a POSIX shell script that detects the platform (OpenWrt, QSDK, systemd), downloads the binary and optional kernel modules from the project site, verifies the ELF header and an SHA-256 checksum when available, writes a default environment-based configuration at `/etc/wmesh/wmesh.conf`, and registers the service (procd on OpenWrt, systemd elsewhere). It supports `curl`, `wget` and OpenWrt's `uclient-fetch`. It never edits the wireless configuration. Release tarballs are cross-compiled for arm64, armv7, armv5, mips, mipsle, mips64, mips64le and amd64 (`tools/release-build.sh`). In a stock OpenWrt AArch64 root filesystem, install, upgrade and uninstall each completed cleanly and the upgrade preserved operator settings.

## 5 Evaluation

We ask five questions. How quickly does the control plane form, detect failures and recover? Does loss or delay cause false alarms? Can recorded, forged or delayed datagrams change the view? When a radio link breaks, how long until the daemon has it carrying traffic again? Do those results hold on real hardware, and what does the link it manages deliver?

### 5.1 Method

<figure><img src="fig/testbed.svg" alt="Three testbed topologies: three nodes on one shared segment; a line where node A forwards between the controller and node B; and three nodes joined only by two simulated 6 GHz radio links." width="320"><figcaption><b>Figure 3.</b> Testbed topologies. C is the controller; A and B are agents. In (c) each node has a low-band and a high-band 6 GHz radio and no wire joins the nodes.</figcaption></figure>

**Emulated-link testbed.** Three unmodified `wmeshd` processes, one controller and two agents, run in separate Linux containers with their own network namespaces. Links are virtual Ethernet segments shaped with `netem` [20] for loss and delay. In the *shared* topology (Figure 3a) all three nodes are on one segment and agents discover the controller by multicast, as on a bridged backhaul. In the *line* topology (Figure 3b) A forwards between the controller and B, so every datagram between them crosses A. This testbed isolates the protocol: it has no radios.

**Simulated-radio testbed.** A QEMU virtual machine runs stock OpenWrt 24.10 (Linux 6.6) with the kernel's `mac80211_hwsim` driver providing six simulated radios. Three containers, each an overlay of the OpenWrt root with its own network and mount namespaces, hold two radios each: one on a low 6 GHz channel (37, 6135 MHz) and one on a high channel (149, 6695 MHz), both 80 MHz wide (Figure 3c). The controller node runs an access point on its low radio; agent A joins it with a station on its low radio and runs an access point on its high radio; agent B joins A on its high radio. Access points are stock `hostapd` with WPA3-SAE and protected management frames; the stations are created, authenticated and kept by `wmeshd` through the same `nl80211` and `wpa_supplicant` interfaces it uses on a router. The links are bridged in four-address mode. Nothing but the radios joins the containers, so discovery, every control datagram and all test traffic cross simulated Wi-Fi, and B is two radio hops from the controller.

The simulated medium is ideal: every frame is delivered, with no path loss, interference or contention. Times on this testbed therefore include scanning, SAE, association, bridging and the control exchange, exactly as the real software performs them, but none of the delay a real channel adds.

**Procedure.** The stale threshold is *T* = 6 s on both testbeds, one fifth of the default, so that accuracy is tested where it is hardest. Each case has a pass bound written into the test script: 10 s for a node to be verified in the view or for a broken link to carry traffic again, 20 s for a link formed from nothing, and *T* + 5 s for a dead node to be flagged. Times are read from the controller's published view and from the interfaces themselves, polled every 0.05 to 0.1 s, and start when the fault-injection command returns. The validation suites run 24 emulated-link cases and 13 simulated-radio cases, each six times; we report the median and the range.

**Hardware.** Two T2 routers (Qualcomm IPQ9574, two 6 GHz radios plus 2.4 and 5 GHz, Linux 5.4, QSDK-based OpenWrt) in production use, with the daemon installed additively: their wireless configuration was byte-identical before and after. Counters come from the vendor's statistics tool and are read as differences around each run.

### 5.2 Formation, failure and recovery of the control plane

| Case | Event | Median (s) | Range (s) | Bound (s) |
|---|---|---:|---:|---:|
| S1 | Mesh forms by multicast discovery | 0.4 | 0.2–0.6 | 10 |
| S3 | Node dies: flagged stale | 5.3 | 4.1–6.1 | 11 |
| S4 | Node restarts: new boot verified | 0.3 | 0.2–0.4 | 10 |
| S5 | Controller restarts: both agents back | 1.5 | 1.0–1.6 | 10 |
| S8a | Node's outbound traffic cut: flagged stale | 5.2 | 4.2–5.9 | 11 |
| S8b | Cut heals: node fresh, same boot | 0.9 | 0.8–2.0 | 10 |
| L1 | Two-hop line forms through relay | 0.4 | 0.2–0.7 | 10 |
| L2 | Relay daemon hangs: relay flagged | 5.5 | 5.0–5.6 | 11 |
| L3 | Relay daemon resumes: fresh again | 0.2 | 0.2–0.4 | 10 |
| L4 | Relay node cut off: both flagged | 4.9 | 4.5–6.0 | 11 |
| L5 | Relay node returns: both fresh | 0.9 | 0.3–1.2 | 10 |

*Table 1. Control-plane formation and recovery on the emulated-link testbed, T = 6 s, over six runs. Every run met every bound.*

Table 1 and Figure 4 give the timed cases. Formation and re-verification take well under two seconds because a new boot is challenged the moment it announces. Detection tracks the configured threshold: a node is flagged *T* after the last challenge it is known to have answered, which in steady state was issued up to two seconds before the fault, so the measured figures sit at or a little under *T*. When a node dies, the engine emits a rejoin directive for it (S3b) while the surviving node's reports continue uninterrupted (S3c); when it returns, the directive is withdrawn.

<figure class="wide"><img src="fig/recovery.svg" alt="Dot-and-range chart of recovery and detection times for both testbeds. Formation and rejoin cluster below two seconds; detection clusters near the six-second threshold." width="660"><figcaption><b>Figure 4.</b> Median (dot) and range (bar) of each timed case. Open dots are detection cases, which track the silence threshold <i>T</i> = 6 s (dashed) by design; filled dots are formation and repair, which the system should make as short as it can. Emulated links: six runs. Simulated radios: six runs.</figcaption></figure>

The line topology separates the daemon from the data path. When the relay's daemon is frozen but its kernel keeps forwarding (L2), the relay is flagged and the node behind it keeps reporting through it: a control-plane fault on a relay does not take its subtree out of the view. When the relay node itself is cut off (L4), both it and the node behind it are flagged within the bound, and both return without restarts when the link is restored (L5).

### 5.3 Loss and delay

| Case | Condition | Result |
|---|---|---|
| S2 | No impairment, 30 s | No node flagged in any run |
| S6 | 30% loss each way on every node, 60 s | No node flagged in any run |
| S7 | 150 ± 50 ms delay each way, 30 s | No node flagged in any run |
| L6 | B's outbound hop: 25% loss, 40 ± 10 ms, 45 s | No node flagged in any run |

*Table 2. Accuracy under impairment, T = 6 s. A flag here would be a false alarm, since no node was stopped.*

No impairment case produced a false alarm in any run (Table 2). To isolate the effect of the fast-retry policy, we ran a ten-minute ablation with both agents alive and counted stale flags in the controller log, comparing the production policy against an ablation build that differs only in retrying an unanswered Query every 6 s instead of starting at 0.5 s.

| Loss each way | Policy | False flags | Reports accepted |
|---:|---|---:|---:|
| 30% | Fixed 6 s retry | 102 | 175 |
| 30% | Backoff from 0.5 s | 1 | 473 |
| 40% | Fixed 6 s retry | 100 | 90 |
| 40% | Backoff from 0.5 s | 2 | 413 |

*Table 3. Ten-minute soak per row, two live agents (1,200 node-seconds), T = 6 s. A false flag is a live node reported stale. Reports accepted is the controller's count of Reports it accepted from the two agents.*

Table 3 shows the effect. Because liveness is dated by a round trip, a controller that waits six seconds to retry a lost Query cannot keep a 6 s threshold under loss: the fixed policy flagged live nodes 102 times at 30% loss and 100 times at 40%, against 1 and 2 with fast retry, which also got 2.7 and 4.6 times as many reports through. The few flags that remain are the cost of the stress setting: the threshold here is three announce intervals, and at 40% loss in each direction a live node will occasionally go six seconds without a completed round trip. At the default threshold of 30 s that would take fifteen consecutive intervals of loss.

### 5.4 Impostors, replay and late delivery

Seven cases attack the view on the shared segment. An impostor that claims a live node's identifier with a wrong key (S9) and a node whose identifier is not configured (S10) are both ignored: the view kept exactly two nodes, the real node's boot was unchanged, and its reports kept arriving.

For replay, we captured every datagram the controller received from a live agent over 12 s. In S11 the agent was then restarted and, once its new boot was verified, the recording was replayed at the controller for 15 s from another address. The view kept the new boot and the real agent kept reporting. In S12 the agent was killed and its own most recent traffic replayed continuously for 30 s. The dead agent was flagged in a median of 5.2 s, in line with the 5.3 s measured with no attacker (S3).

Replay uses datagrams the controller has already seen. S13 tests the harder case of datagrams it has not: the controller is frozen with an agent's last announces queued at its socket, the agent is killed, and the queue is delivered only after the agent has been dead for longer than *T*. Every queued announce is authentic and in order. The controller flagged the agent within 0.1 s of resuming and it stayed flagged in every run, because each announce vouched only for the challenge it named. The same test against the previous build, which dated liveness by arrival, fails: it treats the late announces as fresh and reports the dead node alive.

S14 floods the controller with recorded announces from two boots it never verified, alternated at ten per second for 20 s, after a controller restart has erased its memory of them. Each is authentic, so each draws a probe; the question is whether that disturbs the live boot. It does not: the live agent was never flagged, its boot was kept, and its reports kept arriving throughout. S15 raises the rate to forty per second and restarts the agent in the middle of it, so that the recordings arrive interleaved with the genuine new boot's announces. The new boot was verified in a median of 0.5 s.

### 5.5 Radio links

| Case | Event | Median (s) | Range (s) | Bound (s) |
|---|---|---:|---:|---:|
| W1 | Agents start: both radio hops form, both verified | 2.5 | 2.0–2.5 | 20 |
| W5 | Leaf deauthenticated by its AP: traffic flows again | 1.6 | 1.6–2.4 | 10 |
| W6a | Root AP dies: both agents flagged | 5.2 | 5.0–5.6 | 11 |
| W6b | Root AP restarts: both agents fresh | 2.2 | 1.4–3.0 | 10 |
| W7 | Leaf station interface destroyed: link rebuilt | 2.3 | 1.9–3.0 | 10 |
| W8 | Leaf supplicant killed, respawned after 1 s: link rebuilt | 3.0 | 2.9–3.0 | 10 |
| W9 | Leaf daemon restarts: control back | 0.1 | 0.0–0.2 | 10 |
| W10a | Relay node dies: it and the leaf flagged | 5.0 | 4.3–5.5 | 11 |
| W10b | Relay node restarts: both hops form, leaf reachable | 1.5 | 1.0–2.6 | 20 |
| W11 | Longest gap in a 50 ms ping stream across a leaf deauthentication | 1.2 | 1.2–1.3 | 3 |

*Table 4. Formation and repair on the simulated-radio testbed (6 GHz, 80 MHz, WPA3-SAE, four-address bridging), T = 6 s, over six runs. Every run met every bound.*

Table 4 and Figure 4 give the results with radios in the loop. From a cold start, the two agents created their station interfaces, completed SAE on channels 37 and 149, were bridged, discovered the controller by multicast over the radio and were verified in a median of 2.5 s (W1). The controller's view then showed each backhaul as a measured link with signal strength and no heal directive (W2), each agent's two 6 GHz radios with the backhaul radio on the right channel (W4), and a ping stream from the leaf to the controller crossed both radio hops without loss while the containers had no other interface (W3).

Repair is local and fast. A leaf deauthenticated by its access point was carrying traffic again in 1.6 s, with the supplicant reconnecting and the daemon standing back (W5); a continuous ping stream across the same fault lost at most 1.2 s (W11). When the station interface was deleted outright, the daemon noticed at its next check and rebuilt the link in 2.3 s (W7); when the supplicant process itself was killed and respawned, 3.0 s (W8). Restarting the leaf's daemon did not disturb the link at all: no ping was lost and the control plane was back in 0.1 s (W9), because a restarted daemon adopts a matching station interface instead of re-creating it.

Faults upstream propagate as they should. With the root's access point down, both agents were flagged (W6a) and both were fresh 2.2 s after it was restarted, including the leaf two hops away (W6b). With the relay node's whole stack killed, it and the leaf behind it were flagged (W10a), and 1.5 s after the relay's access point, supplicant and daemon were started again both radio hops had re-formed and the leaf was reachable (W10b).

This testbed also found two defects that no emulated link could. Radios reported channel 0, because the daemon read the channel from one named interface per radio instead of from whichever interface was active; and a destroyed station interface took up to 15 s to rebuild, because link health was checked on a 15 s timer. Both are fixed in the version measured here; the repair times above are after the fix.

### 5.6 Hardware

The build evaluated above was then installed on the two routers, one as controller and one as agent, with the control plane carried over the backhaul it manages. The link is 6 GHz channel 129 with a 160 MHz channel under WPA3-SAE with protected management frames. It negotiated 802.11be (EHT) with four spatial streams in each direction at 22 dBm, with a noise floor of −92 dBm and a per-chain signal-to-noise ratio of 26 to 39 dB at the agent; about 90% of frames went at EHT MCS 11 (1024-QAM 5/6), an average physical rate of 4,804 Mbit/s.

| Case | Event | Trials | Result |
|---|---|---:|---|
| H1 | Controller verifies the agent over the radio | 1 | 5 radios reported with band and channel; backhaul link measured; no heal directive |
| H5 | Access point deauthenticates the station | 5 | Link back in 0.36–0.41 s; traffic back in 0.38–1.47 s |
| H7 | Station interface destroyed | 6 | Rebuilt and re-associated in 1.4–3.0 s (median 2.4 s) |
| H9 | Agent daemon restarted | 3 | 0 of 70 pings lost in each; new boot verified each time |
| H13 | Round-trip time, controller to agent | 50 | 1.7 / 2.0 / 2.9 ms (min / mean / max) |

*Table 5. Repair and latency on two T2 routers over a real 6 GHz channel. Times were polled every 50 ms on the agent and are counted from the moment the link was seen down.*

The repair times in Table 5 are close to those on the simulated radios (Table 4): 0.4 s for the link and at most 1.5 s for traffic after a deauthentication against 1.6 s simulated, and a median of 2.4 s to rebuild a destroyed station interface against 2.3 s. H7 is also the first time the dependency-free adapters created an interface and completed SAE on the Qualcomm driver. As in the simulation, restarting the daemon did not disturb the link.

| Direction | Traffic | Mbit/s | Retried | Lost |
|---|---|---:|---:|---:|
| A → C | TCP, 1 stream | 1,334 | 2.1% | 0 |
| C → A | TCP, 1 stream | 1,273 | 4.0% | 0 |
| A → C | TCP, 4 streams | 1,329 | 2.7% | 0 |
| C → A | TCP, 4 streams | 1,483 | 4.5% | 0 |
| A → C | TCP, 8 streams | 1,416 | 2.1% | 0 |
| C → A | TCP, 8 streams | 1,568 | 4.7% | 0 |
| A → C | UDP, 4 × 400 Mbit/s | 1,286 | 2.1% | 0 |

*Table 6. iperf3 across the backhaul between agent (A) and controller (C), 20 s per run, endpoints on the routers themselves. Retried and Lost are the sending radio's own counters around each run: frames it had to resend, and frames it failed to deliver or dropped.*

<figure><img src="fig/hardware.svg" alt="Bar chart of iperf3 throughput for seven runs on the hardware link, between 1,273 and 1,568 Mbit/s." width="320"><figcaption><b>Figure 5.</b> Throughput of each run in Table 6. The runs differ little because the routers' processors, not the radio, set the limit.</figcaption></figure>

Table 6 and Figure 5 give throughput and the radio's delivery counters. No run had a TCP retransmission, a failed or dropped frame, or a receive, CRC or decryption error; the UDP run lost 0.03% of datagrams with 0.04 ms of jitter. The retried frames are link-layer retransmissions that succeeded, the cost of running at the second-highest modulation the standard defines; an earlier series the same day, with the signal 4 to 5 dB stronger, retried 0.6%. Throughput here is bounded by the routers' processors, which generate and sink the traffic (the receiving controller sat at about 60%), not by the radio. Measuring the radio's ceiling needs traffic from separate hosts behind each router.

The hardware also exposed a defect that neither testbed could. Round-trip time from controller to agent first measured 1.7 to 115 ms in a sawtooth, although the standard interface reported power save off: the driver's own power-save mode was dozing the station, so the access point held each frame until its next beacon. The daemon now turns power save off on the backhaul station, by the standard command and the platform's own tool, whenever it forms or adopts the link; H13 is measured after that change, and the frames dropped at the agent's interface in the earlier series went to zero with it.

Three things were outside the daemon in these runs: the root's backhaul BSS was provisioned through the platform's own configuration, the station interface carried a hand-set address, and a firewall rule for the control port was added by hand on each router. A reverse-direction UDP run was not completed.

### 5.7 Multi-link backhaul

Both routers have two 6 GHz radios, one for the lower and one for the upper part of the band, on a shared multi-link wiphy. We joined them into a single WPA3-SAE association over 5955 MHz and 6595 MHz, each 160 MHz wide, with simultaneous transmit and receive on both links. The platform's own configuration path could not do this: it created the interfaces, but `hostapd` then failed every added 6 GHz BSS and the production 6 GHz networks on both radios stayed down until the configuration was rolled back. Built at run time instead, with the access point's links added to the running `hostapd` from our own configuration, the association formed and the production networks were not disturbed. The access point side was built by hand; the station side was then created, joined and supervised by the daemon, and the controller showed the agent with two backhaul radios and two measured backhaul links.

| Path | TCP | One link | Two links | Upper | Retried | Lost |
|---|---:|---:|---:|---:|---:|---:|
| A → C | ×1 | 1,334 | 1,216; 1,226 | 46% | 1.3% | 0 |
| C → A | ×1 | 1,273 | 1,063; 1,004 | 48% | 1.3% | 0 |
| A → C | ×4 | 1,329 | 2,431; 1,648 | 48% | 1.0% | 0 |
| C → A | ×4 | 1,483 | 1,158; 2,615 | 50% | 2.0% | 0 |
| A → C | ×8 | 1,416 | 1,930; 2,704 | 49% | 1.6% | 0 |
| C → A | ×8 | 1,568 | 2,872; 2,817 | 49% | 2.5% | 0 |

*Table 7. TCP throughput in Mbit/s, by number of streams, over one 6 GHz link (Table 6) and over the two-link association (two runs of 15 s each), endpoints on the routers. Upper, Retried and Lost are from the per-link radio counters around the second run: the fraction of frames carried by the 6595 MHz link, frames the agent's radios had to resend, and frames they failed to deliver or dropped.*

<figure><img src="fig/mlo.svg" alt="Bar chart comparing TCP throughput over one 6 GHz link with the two-link association for six runs; the two-link association reaches up to 2,872 Mbit/s against at most 1,568 on one link." width="320"><figcaption><b>Figure 6.</b> Throughput of Table 7. With one stream the two-link association is no faster; with eight it nearly doubles.</figcaption></figure>

Table 7 and Figure 6 compare the two. The radios shared the traffic almost evenly in both directions in every run, with 1.0 to 2.5% of frames retried and none failed or dropped. Throughput rose from at most 1.6 Gbit/s to as much as 2.9 Gbit/s with eight streams, but not with one, and the four-stream runs varied between 1.2 and 2.6 Gbit/s. A single TCP stream is bound by one processor core on the routers, which also generate and sink the traffic, so these figures still understate the radios.

| Case | Event | Trials | Result |
|---|---|---:|---|
| M3 | Station link scan strategy | 2 + 4 | Link back in 1.75 s with a full-band scan, 0.53 s with each link scanning only its own channel |
| M4 | Access point deauthenticates the multi-link station | 6 | Both links back in 0.5 s; traffic back in 1.4–1.5 s (four trials) or 2.9–3.0 s (two) |
| M5 | One access point link disabled | 1 | Whole association lost, and the other access point link with it, until both were re-enabled |
| M6 | Station interfaces removed | 2 | Removing links is safe; removing the multi-link device crashed the router |

*Table 8. Faults on the two-link association. M4 is the gap in a 2 Mbit/s UDP stream from agent to controller, in 100 ms bins.*

Table 8 lists what the faults showed. The scan result in M3 came with a trap: a link told to scan its partner's channel as well as its own never joined at all. In M4 the radios were back in about half a second, as on the single link, yet traffic waited a further second. The access point's log shows why: it sends the first message of the key handshake before the station's links are up, and repeats it exactly 1.000 s later, a fixed timer in this `hostapd`. The same second explains the spread of 0.38 to 1.47 s in case H5 of Table 5. An early build of the manager made M4 worse, to 5.2 and 5.4 s in two of five trials, by restarting a station it had caught between two steps of its own rejoin; the 3 s idle rule of Section 3.6 removed that, and six further trials showed no restart by the daemon.

M5 and M6 are limits of the platform that the design now has to work around. A multi-link access point does not survive the loss of one of its links: the association drops and stays down until both links are restarted, which nothing yet does automatically. On the station, deleting the multi-link device makes the kernel dereference a freed object and the router reboots, and adding a station link to a radio that already carries a station interface hung the router once. Both happened on the production agent during these tests. The daemon therefore reuses the device, deletes only links, and frees a radio before using it.

Four cases were not measured because the site lost its management connection during the tests: the daemon restarting a station that has fallen idle, the fallback to the single link, the return to the multi-link network, and a daemon restart under traffic. One further experiment failed. With the agent's wired uplink disabled at the switch and a standby route through the controller in place, the agent did not come back online, although the same route had carried its traffic a few minutes earlier with the cable connected; the cause is not yet known.

### 5.8 Tests and simulation

All packages pass `go test` on Linux. Protocol tests cover tampering with the ciphertext, tag and authenticated header fields, wrong keys and senders, version rejection, nonce reuse, replay of each message type across restarts of either side, traffic withheld and released after its sender died, challenge expiry, retry backoff and superseded challenges, key-rotation overlap, session-key separation, and a fuzzed report parser. A discrete simulator drives real protocol objects through loss, duplication, reordering, partition and merge, simultaneous reboot, and a 128-node network.

### 5.9 Comparison with EasyMesh convergence targets

Table 9 places the recovery times measured in Sections 5.2–5.7 beside the EasyMesh specification's design targets [22] and the convergence figures documented by Cisco for the Catalyst 9800 enterprise controller [21]. These are not results from a controlled experiment under identical conditions: the EasyMesh column is a specification target, the Cisco column is vendor documentation for a different hardware and software stack, and the WantasticMesh column is a measurement on two IPQ9574 routers with one 6 GHz link and a 6 s stale threshold. The comparison is offered to situate the measured values against the only published reference points available, not to claim equivalence of testbeds.

| Metric | EasyMesh Spec Target | Cisco 9800 (Std / Very Fast) | WantasticMesh (Measured) |
|---|---|---|---|
| Wi-Fi backhaul switchover | < 10 s (dedicated 5 GHz) | 21 s / 4 s | 0.4 s link; 1.6 s traffic (W5, H5) |
| Ethernet backhaul switchover | < 5 s | — | — (not tested) |
| Multi-hop switchover | < 15 s | — | 1.5 s, two hops (W10b) |
| Failure detection | Not specified | Not specified | 5.3 s at *T* = 6 s (S3) |
| Node re-verification after restart | Not specified | — | 0.3 s (S4) |
| Link rebuild after destruction | Not specified | — | 2.4 s (H7) |
| Throughput (iperf3, single link) | No published benchmark | No published benchmark | 1,273–1,568 Mbit/s (Table 6) |
| Throughput (iperf3, MLO two-link) | No published benchmark | No published benchmark | Up to 2,872 Mbit/s (Table 7) |

*Table 9. Convergence targets and measured values. EasyMesh targets are from the specification [22]; Cisco figures are from the IOS XE 17.12 documentation [21]. WantasticMesh values are medians from the evaluation in this paper, with the case identifier in parentheses. A dash indicates that the metric was not applicable or not documented for that system.*

Three observations bear emphasis. First, no independent, peer-reviewed throughput benchmark for an EasyMesh backhaul was found in the literature. The throughput figures in Table 6 and Table 7 therefore stand without a direct comparison; they are bounded by the routers' processors, not by the radio (Section 5.6). Second, the EasyMesh specification targets are stated without a methodology, stale threshold, or trial count, so the degree to which a conforming implementation meets them under loss or contention is unknown. Third, all WantasticMesh hardware measurements are from one two-node link on a short, clean 6 GHz channel; whether the same times hold at the multi-node, multi-hop scale that EasyMesh targets is an open question (Section 6).

### 5.10 Observing the radio and the receiver

<figure class="wide"><img src="fig/capability-decision.svg" alt="Authenticated freshness and captured capabilities precede repeatable service qualification. Missing evidence retains the baseline. AI can issue a scoped advisory." width="650"><figcaption><b>Figure 7. A fresh peer report starts the measurement process.</b> The upper sequence shows deterministic admission for an operating point. Model inference is separately gated by input availability. A failed evidence check leaves the prior operating point or returns an insufficient-evidence result.</figcaption></figure>

A temporary planner sampled native counters on the active 6 GHz peer. When the AP received 6,305,588 bytes and sent 79,992, its reported TX/RX PHY rates were 6.376 and 1.987 Gbit/s. Their arithmetic mean was 4.182 Gbit/s. The byte-weighted estimate in Section 3.7 was 2.004 Gbit/s. With predominantly outgoing traffic it was 4.191 Gbit/s on the same pair. The observed transfers exercised the estimator at 32 Mbit/s. They did not saturate the link. A separate simulation paired both estimator revisions on 4,800 generated two-to-six-peer groups across two seeds. Under mixed demand, mean aggregate payload increased 2.51–2.57% and the mean slowest-client result decreased 0.87–1.06%. This tradeoff was measured in simulation. A one-peer field observation cannot establish multi-client scheduling fairness. [Estimator inputs, field readbacks and simulation protocol](https://github.com/kmoz000/mesh/tree/ef098cbc5051381c4ecda42156203b7fe281896b/docs/validation/evidence/t2-asymmetric-airtime-game)

In separate 30-second windows, four two-stream iperf3 processes supplied eight active TCP streams. The reference pair held its 6595 MHz, 160 MHz association. The two matching root-to-relay offers delivered 2.0766 and 2.0780 Gbit/s. Two relay-to-root offers delivered 2.0979 Gbit/s each. All 560 concurrent ICMP probes returned. Loaded p95 ranged from 6.621 to 8.838 ms and bulk TCP retransmissions were zero in these four windows. Testing the directions at the same time produced a different operating point. In two matched 18-second windows each receiver obtained 1.197 Gbit/s concurrently, 2.394 Gbit/s combined. Their loaded ICMP p95 values were 9.07 and 8.76 ms. A later session exceeded 10 ms at the same offer and qualified a lower offer on repeat. These measurements count receiver payload and distinguish the traffic direction, concurrency and latency probe. [Directional receipts](https://github.com/kmoz000/mesh/tree/ef098cbc5051381c4ecda42156203b7fe281896b/docs/validation/evidence/t2-root-parent-handover/sustained-directional-calibration) · [Bidirectional trials](https://github.com/kmoz000/mesh/tree/ef098cbc5051381c4ecda42156203b7fe281896b/docs/validation/evidence/t2-balanced-write-size) · [Independent rate search](https://github.com/kmoz000/mesh/tree/ef098cbc5051381c4ecda42156203b7fe281896b/docs/validation/evidence/t2-balanced-boundary)

### 5.11 Application latency changes the qualified rate

The root received eight relay-to-root bulk TCP flows for 18 seconds per slot. During the loaded interval a separate root process scheduled 160 fresh TCP connections, each with a 1 KiB application echo and an 80 ms deadline. Two stock windows bracketed two windows with receive steering on both devices and sender pacing at 2.10 Gbit/s. Endpoint identities, RF association and independent management reachability were checked. Both tuned windows delivered 2.096 Gbit/s and completed all 160 transactions by 80 ms. Stock delivered 1.346 and 1.378 Gbit/s, with 28 and 27 on-time transactions. The tuned p95 values were 17.81 and 20.22 ms and bulk TCP registered 844 and 362 retransmissions. Field RSSI stayed between −43 and −44 dBm across the bracketing samples. Pacing and receive steering changed together, so this experiment estimates their joint effect. [Protocol, scoring code and captures](https://github.com/kmoz000/mesh/tree/ef098cbc5051381c4ecda42156203b7fe281896b/docs/validation/evidence/t2-reverse-application-service)

<figure class="wide"><img src="fig/application-operating-points.svg" alt="Eight physical reverse bulk-load windows plot receiver goodput and application p95. Two 1.075 Gbit/s offers qualified below 10 ms, while both 2.100 Gbit/s offers exceeded it." width="650"><figcaption><b>Figure 8. Lowering bulk load brought the 1 KiB transaction p95 under 10 ms on repeat.</b> Each row is an 18-second hardware window. Left, common-clock receiver goodput. Right, all 160 scheduled transactions including timeouts, with a logarithmic time axis and the 10 ms target dashed. Right-facing markers at 80 ms indicate a censored p95. Numeric row labels give aggregate offered Gbit/s. The upper four rows belong to the stock and tuned comparison and the lower four to a subsequent rate search.</figcaption></figure>

The separate preregistered search reduced the offered rate by 20% following a failed window. Each passing window required receiver goodput at least 98% of its offer, all 160 echoes by 80 ms, p95 at most 10 ms and zero bulk TCP retransmissions. Two passing windows at the same setting were required. Offered rates of 1.680 and 1.344 Gbit/s missed p95 at 12.14 and 10.80 ms. At 1.0752 Gbit/s offered, both repeats delivered 1.073 Gbit/s with p95 of 9.58 and 9.28 ms and zero retransmissions. The original 2 Gbit/s application target remains open. The interval between the last two offers was untested. A separate default/CS1/default marking comparison at the higher offer also missed 10 ms in all four windows. Captured IP headers verified the marking, while firmware queue assignment was unobserved. [Search and replay](https://github.com/kmoz000/mesh/tree/ef098cbc5051381c4ecda42156203b7fe281896b/docs/validation/evidence/t2-reverse-application-service/search) · [Marking comparison](https://github.com/kmoz000/mesh/tree/ef098cbc5051381c4ecda42156203b7fe281896b/docs/validation/evidence/t2-reverse-application-service/background)

**Client steering and mesh parent changes.** Ten directed transitions of a managed SAE/PMF station between two BSSIDs on the same 2417 MHz AP radio reached target authorization ten times. The service completed 1,376 of 1,500 scheduled TCP connections. From the relay's monotonic sample clock, the ten intervals from the last successful connect attempt to the next successful attempt had a conventional median of 1.250 s (middle pair 1.200 and 1.300 s) and range 1.200–1.801 s. These are sampled service gaps for a same-radio BSSID change. A separate cohosted physical mesh-parent trial passed both leaf-initiated probes on parent A but only one of two root-initiated return probes. The gate therefore withheld the move to B. The physical mesh-parent interruption time remains unmeasured. [Station traffic sequence](https://github.com/kmoz000/mesh/tree/ef098cbc5051381c4ecda42156203b7fe281896b/docs/validation/evidence/t2-roam10-alpha8-relay) · [Protected parent trial and reverse check](https://github.com/kmoz000/mesh/tree/ef098cbc5051381c4ecda42156203b7fe281896b/docs/validation/evidence/t2-independent-front-a/repeat)

### 5.12 Field prediction across traffic regimes

The original link-health classifier has 17 inputs, two hidden layers of 16 and 8 ReLU units, and three output scores. Its 451 signed 16-bit parameters occupy 902 bytes. A T2 microbenchmark timed a single inference at 1.07 µs. This model needs counters omitted by the stable T2 profile. The newer traffic-demand advisory evaluated below uses native byte counters and past demand. It runs alongside deterministic decisions. The tests assess early warnings against separate service measurements. They do not attribute the forwarding results in Section 5.11 to either neural classifier.

In the new 6 GHz holdout, frozen models read the same RF observations. A separate application oracle recorded fresh 1 KiB TCP transactions with an 80 ms deadline. A scripted schedule exercised gradual and abrupt loads in each direction and moderate-only controls. From 148 samples the two models produced 141 comparable warmed predictions. Both warned roughly nine seconds before the two gradual slowdowns and missed both abrupt ones. The direction-invariant challenger warned in 10/83 quiet windows, compared with 14/83 for V2. Applying that frozen challenger to three separate earlier 5 GHz sessions removed all six V2 quiet warnings but also all six of its nine eligible onset detections. Quiet windows have overlapping 12-second futures. Their counts are descriptive and cannot be treated as independent trials. [Preregistered frozen comparison, service oracle and historical replay](https://github.com/kmoz000/mesh/tree/ef098cbc5051381c4ecda42156203b7fe281896b/docs/validation/evidence/t2-directional-demand-holdout)

<figure class="wide"><img src="fig/field-advisory.svg" alt="V2 detected six of nine 5 GHz onsets while the challenger detected zero. Both detected two of four 6 GHz onsets. Quiet warnings decreased on both bands for the challenger." width="650"><figcaption><b>Figure 9. Fewer quiet warnings at 6 GHz did not transfer into earlier detection at 5 GHz.</b> Labels give numerator and denominator. Left, distinct eligible slowdown onsets with an advance warning. Right, quiet windows with a warning. Rows pair the two frozen models on identical observations. The 5 GHz rows pool three archived sessions and the 6 GHz rows use one new session.</figcaption></figure>

For reproduction, the operating-point archive provides a scorer for each raw iperf3 and application capture. Run <code>python3 score.py</code> in the service comparison directory and <code>python3 replay.py</code> in its search and background subdirectories. The advisory archive includes its frozen protocol, raw capture, RF feature coverage, independent service oracle, paired contemporaneous scores and historical replay. Figure generation reads the resulting JSON directly. Preserve phase order, failure outcomes, repeat count, traffic orientation and offered load when comparing a new deployment.

## 6 Limitations and Future Work

**Radio simulation.** The original three-node hwsim testbed used an ideal propagation model. Association loss and repair can interrupt packets even on this model. RF contention, interference and isolation between collocated radios require hardware measurements.

**Hardware coverage.** The field campaigns use the same two short-range reference routers. Independent repeats characterize a setting on that pair. They supply neither a population confidence interval nor a ceiling for other radios. The throughput workloads run at the router endpoints. Separate traffic generators, multiple active clients, diverse obstructions and independent sites are needed to distinguish endpoint limits from medium limits.

**AP ownership.** The original experiments provisioned access points separately. Current platform-specific helpers can form protected APs under an explicit ownership and rollback contract. Shared-PHY AP/STA concurrency and per-member MLO recovery still require qualification on each driver and role.

**Multi-link evidence is thin.** The two-link association was measured on one pair of routers in one session, with one or two runs per traffic pattern, and four of its fault cases were not run. The link creation step depends on the platform's own `iw`, because affiliating a link with a multi-link device uses a vendor attribute. Rejoin is held to about 1.4 s by the access point's handshake timer, which the daemon cannot change.

**Uplink failover.** A later dedicated TCP campaign exercised seven physical Ethernet carrier faults. Both directions returned to wired payload within 4.466 s every time. Six original sockets delivered every record, one reset, and one run met every preregistered criterion. The remaining three scheduled trials were unrun. This supports scoped wired failover and exposes an unresolved continuity condition. [Carrier faults and packet evidence](https://github.com/kmoz000/mesh/tree/ef098cbc5051381c4ecda42156203b7fe281896b/docs/validation/evidence/t2-carrier-ten-physical)

**Parent selection.** The baseline can retain one configured uplink. A candidate actor can evaluate an alternate parent and verify source-bound service in simulation. In the two-chassis protected physical trial, the leaf reached parent A. The return probe later delivered one of two replies, so the gate withheld the move to B. End-to-end physical two-parent roaming and its interruption time remain open. [Hardware acceptance record](https://github.com/kmoz000/mesh/blob/ef098cbc5051381c4ecda42156203b7fe281896b/docs/validation/advertised-feature-acceptance.md)

**Wireless credentials.** The backhaul passphrase is derived from one network-wide key, so one compromised node exposes the wireless data plane of the others. Per-node backhaul credentials are future work.

**Controller as a single point.** There is one controller. Agents keep forwarding and keep their backhaul associated without it, but nothing recomputes directives until it returns. Controller election is not designed.

**State kept in memory.** Replay state, including the list of retired boots, is lost when the controller restarts. A recorded Announce from an old boot then draws a Query again; it still cannot produce the Report that would be needed to be believed.

**Denial of service and dishonest nodes.** There is no per-source rate limit on the control port. An attacker who replays recorded announces from unproven boots makes the controller answer each with a probe of about the same size, to an address of the attacker's choosing: a reflector without amplification. An attacker who only delays an agent's reports by more than about four seconds stops its telemetry from updating while the agent still counts as alive; the controller flags such a node as having stale telemetry but cannot prevent it. An attacker who can observe an agent's announces and deliver copies ahead of the originals, from its own address, can draw the controller's first Queries to itself; the controller repeats an unanswered Query to each further source of the same announce, which defeats this unless the attacker also suppresses the original. A flood large enough to fill the controller's socket buffer is outside what the protocol can answer. A node with a valid key can misreport its own telemetry, including links it claims to other nodes.

**Actuation scope.** The original controller emitted coordination directives. Current hardware actions require the exact interface, supported control and rollback path to be verified. The field results apply to the individually identified operations. Native hardware TDMA scheduling across mixed clients, client roaming distributions and a repeatable operating point satisfying both 2 Gbit/s and 10 ms application p95 remain to be demonstrated.

## 7 Conclusion

Controller-issued challenge timestamps bound the useful lifetime of authentic reports without requiring synchronized nodes. An airtime estimate benefits from accounting for the observed direction of bytes, while endpoint experiments remain necessary to select a rate for a service. A T2 pair delivered above 2 Gbit/s with low ICMP p95 in separate directional runs. The same radio association qualified 1.073 Gbit/s under a stricter TCP transaction deadline in reverse traffic. The field predictor also changed behavior across regimes. Together these results support retaining the last qualified deterministic path until a candidate, a particular application budget and the available telemetry have been tested together. Replication on separate sites, multiple competing clients and other radio capabilities is the next test of external validity.

## Availability

WantasticMesh is GPL-3.0-licensed. The validation results and hardware measurements are published alongside this paper at [aiwifimesh.wantastic.app](https://aiwifimesh.wantastic.app/). Prebuilt binaries are available on the project site. Linux, the router firmware, the Wi-Fi driver, `hostapd` and `wpa_supplicant` are separate works under their own licenses.

## References

[1] J. Bicket, D. Aguayo, S. Biswas, and R. Morris. Architecture and evaluation of an unplanned 802.11b mesh network. In *Proc. ACM MobiCom*, 2005.

[2] T. D. Chandra and S. Toueg. Unreliable failure detectors for reliable distributed systems. *Journal of the ACM*, 43(2), 1996.

[3] T. Clausen and P. Jacquet. Optimized Link State Routing Protocol (OLSR). RFC 3626, IETF, 2003.

[4] J. Chroboczek and D. Schinazi. The Babel Routing Protocol. RFC 8966, IETF, 2021.

[5] A. Das, I. Gupta, and A. Motivala. SWIM: Scalable weakly-consistent infection-style process group membership protocol. In *Proc. IEEE DSN*, 2002.

[6] D. S. J. De Couto, D. Aguayo, J. Bicket, and R. Morris. A high-throughput path metric for multi-hop wireless routing. In *Proc. ACM MobiCom*, 2003.

[7] J. A. Donenfeld. WireGuard: Next generation kernel network tunnel. In *Proc. NDSS*, 2017.

[8] R. Draves, J. Padhye, and B. Zill. Routing in multi-radio, multi-hop wireless mesh networks. In *Proc. ACM MobiCom*, 2004.

[9] M. Dworkin. Recommendation for block cipher modes of operation: Galois/Counter Mode (GCM) and GMAC. NIST Special Publication 800-38D, 2007.

[10] N. Hayashibara, X. Défago, R. Yared, and T. Katayama. The φ accrual failure detector. In *Proc. IEEE SRDS*, 2004.

[11] G. R. Hiertz, D. Denteneer, S. Max, R. Taori, J. Cardona, L. Berlemann, and B. Walke. IEEE 802.11s: The WLAN mesh standard. *IEEE Wireless Communications*, 17(1), 2010.

[12] IEEE. IEEE Standard for a Convergent Digital Home Network for Heterogeneous Technologies. IEEE Std 1905.1-2013.

[13] IEEE. IEEE Standard for Information Technology, Part 11, Amendment 2: Enhancements for Extremely High Throughput (EHT). IEEE Std 802.11be-2024.

[14] V. Jacobson. Congestion avoidance and control. In *Proc. ACM SIGCOMM*, 1988.

[15] A. Langley, M. Hamburg, and S. Turner. Elliptic Curves for Security. RFC 7748, IETF, 2016.

[16] A. Neumann, C. Aichele, M. Lindner, and S. Wunderlich. Better Approach To Mobile Ad-hoc Networking (B.A.T.M.A.N.). IETF Internet-Draft, 2008.

[17] T. Perrin. The Noise Protocol Framework. Revision 34, 2018.

[18] Wi-Fi Alliance. Wi-Fi EasyMesh Specification, version 5.0, 2023.

[19] D. Harkins. Simultaneous Authentication of Equals: A secure, password-based key exchange for mesh networks. In *Proc. SENSORCOMM*, 2008.

[20] S. Hemminger. Network emulation with NetEm. In *Proc. linux.conf.au*, 2005.

[21] Cisco Systems. Mesh Access Points. In *Cisco Catalyst 9800 Series Wireless Controller Software Configuration Guide, IOS XE Dublin 17.12.x*, 2024.

[22] Wi-Fi Alliance. Wi-Fi EasyMesh Specification, version 6.1, 2025.

# WantasticMesh: A Challenge-Bound Control Plane for Fast Self-Healing Wi-Fi Mesh on Commodity Multi-Radio Routers

The WantasticMesh Project

Revision 0.2, 14 November 2026

*Independent open-source work. "MIT" in this paper refers to the MIT software license; no institutional affiliation or vendor endorsement is implied.*

## Abstract

Multi-radio Wi-Fi routers built on Qualcomm's QSDK ship with a capable radio stack but a closed mesh controller, which makes it hard to see why a mesh healed slowly or to change how it heals. We present WantasticMesh, a small control plane that runs beside the vendor radio stack as one static binary. A controller keeps an authenticated view of every node, detects failures, and computes repair directives; agents report radio and link state and keep their own backhaul associated. The protocol's central rule is that liveness and identity are only ever granted to a message that answers a fresh, one-shot challenge, so neither a recording nor an impostor without the node's key can keep a dead node alive or move a live node's address. We describe the wire format, the boot-pinning exchange, a key schedule that gives recorded reports forward secrecy, and a failure detector that retries a lost exchange in half a second while costing a dead node one datagram every six seconds. On a three-node testbed of real daemons over emulated links, all 21 validation cases passed in each of six runs: a mesh forms in a median of 0.5 s, a failed node is flagged in 5.3 s with a 6 s silence threshold, a restarted node is re-verified in 0.4 s, and a healed partition rejoins in 0.8 s. Replaying recorded traffic neither displaced a restarted node nor delayed detection of a dead one. On two production routers, the 6 GHz backhaul that this control plane manages carried traffic at a Wi-Fi 7 physical rate of 6,376 Mbit/s with no loss. We state plainly what is not yet shown: recovery time of the radio link itself, and multi-hop forwarding on hardware.

## 1 Introduction

A Wi-Fi mesh is two systems. One moves frames: radios associate, encrypt and forward. The other decides: which node is alive, which link is weak, which channel a radio should use, and what to do when a node disappears. On commodity routers the first system is good and getting better; a tri-band Wi-Fi 7 router can hold a multi-gigabit link between two nodes on 6 GHz [13]. The second system is usually a vendor daemon whose state cannot be inspected and whose timing cannot be changed.

This matters most when something fails. An operator who sees a mesh take a minute to recover cannot tell whether the delay was detection, decision or radio re-association, and so cannot fix it. Community mesh work showed two decades ago that the control plane's view of link quality, not the radios, bounds what a mesh can deliver [1, 6]. The same holds for failures: recovery cannot start before detection, and detection is a control-plane property.

WantasticMesh is a control plane built to be small enough to read and safe enough to add to a production router. It does not replace the radio stack and does not forward packets. It runs as a single static Go binary beside the vendor stack, talks to the radios through the standard Linux `nl80211` and `hostapd`/`wpa_supplicant` control interfaces, and never edits the router's wireless configuration.

This paper makes four contributions:

1. A control protocol in which **only a reply to a fresh one-shot challenge grants liveness or identity**. Announcements are hints; a recorded or forged announcement costs the controller one wasted query and gains the sender nothing (Section 3.3).
2. A **key schedule with forward secrecy for telemetry**: reports and acknowledgements are sealed under a session key that mixes an ephemeral X25519 exchange into a per-node long-term key, so a key that leaks later does not open reports recorded earlier (Section 3.4).
3. A **failure detector that separates loss from death**: an unanswered query is retried after 0.5 s with exponential backoff to 6 s, a superseded challenge stays answerable so slow links are not penalized, and announcements carry liveness in between (Section 3.5).
4. A **reproducible three-node validation suite** of 21 pass/fail cases over emulated links, covering formation, failure, restart, partition, loss, delay, impostors, replay and a two-hop relay, together with hardware evidence for the backhaul it manages (Section 5).

We also report what the evaluation does not establish. The testbed has no radios, so it measures the control plane and not how quickly a Wi-Fi link re-forms. Hardware evidence covers one two-node link. Section 6 lists these limits.

## 2 Background and Related Work

**Wireless mesh routing.** Roofnet demonstrated an unplanned 802.11 mesh at city scale and found that link-quality measurement dominated performance [1]; the ETX metric came from the same effort [6]. Multi-radio routing extended the idea to nodes with several radios [8]. Routing protocols such as OLSR [3], B.A.T.M.A.N. [16] and Babel [4], and the 802.11s amendment with its HWMP protocol [11], decide paths inside the mesh. WantasticMesh is complementary to all of them: it does not choose forwarding paths. It supervises nodes and backhaul links and leaves forwarding to whatever the platform provides.

**Vendor mesh control.** Wi-Fi EasyMesh [18] standardizes a controller and agents over IEEE 1905.1 [12] and is what QSDK routers ship. It targets multi-vendor interoperability and client steering. WantasticMesh is not an EasyMesh implementation and does not claim interoperability; it is a separately authenticated overlay that can run beside an EasyMesh stack and observe the same radios.

**Failure detection.** Chandra and Toueg showed that a failure detector can only trade speed for accuracy [2]. SWIM [5] separates suspicion from confirmation and probes suspected members before declaring them dead; the φ accrual detector [10] adapts its threshold to observed arrival times. Our detector is deliberately simpler because the topology is a star of agents around one controller: periodic announcements bound detection time, and fast challenge retries keep accuracy under loss.

**Authenticated channels.** WireGuard [7] and the Noise framework [17] establish that a small, fixed cryptographic construction is easier to get right than a negotiated one. We follow that approach: one AEAD (AES-256-GCM [9]), one curve (X25519 [15]), no negotiation. The backhaul itself is protected independently by WPA3-SAE [19].

## 3 Design

### 3.1 Goals and threat model

The design has four goals. **G1, fast and accurate detection:** a dead node is noticed within a configured silence threshold, and packet loss alone does not make a live node look dead. **G2, no trust without freshness:** nothing an attacker can record or replay changes the controller's view. **G3, bounded resources:** memory and per-datagram work are fixed, because the daemon shares a router with the data path. **G4, additive deployment:** installing or removing the daemon leaves the production wireless configuration untouched.

The attacker can read, drop, delay, reorder and replay any control datagram, and can inject datagrams from any address. The attacker may later obtain a node's long-term control key. We do not defend against a node that holds a valid key and lies about its own measurements, nor against exhaustion of the controller by flooding; Section 6 returns to both.

### 3.2 Architecture

One node is the controller, normally the root that owns the uplink. Every other node runs an agent (Figure 1). The agent gathers its radios' channel, width and utilization, its measured links with signal strength, and an optional GPS position. The controller assembles these into a last-known-good graph that survives silence: a node that stops reporting is flagged stale, not deleted, so its last state is available for repair.

<figure class="wide"><img src="fig/architecture.svg" alt="Three routers, each running a wmeshd process above the standard radio interfaces and the vendor Wi-Fi stack. Control messages flow between the wmeshd processes; the backhaul links join the vendor stacks." width="640"><figcaption><b>Figure 1.</b> WantasticMesh runs beside the vendor radio stack. The controller and agents exchange authenticated control datagrams (dashed); frames are carried by the platform's own backhaul (solid). The daemon reads and acts on radios only through standard Linux interfaces.</figcaption></figure>

On each change the controller runs a coordination engine over the graph. It emits per-node heal directives (a silent node, a missing backhaul link, a backhaul weaker than −75 dBm) and channel moves that reduce co-channel interference while leaving backhaul radios alone. Each agent also runs a local backhaul manager that re-forms its own station link if it drops, so basic repair does not depend on the controller being reachable.

Agents find the controller without configuration by announcing to a link-local IPv6 multicast group; the controller learns an agent's address from a verified message and the agent learns the controller's from its query. On routed backhauls, where multicast does not reach, an agent is given the controller's address.

### 3.3 The challenge-bound exchange

<figure><img src="fig/exchange.svg" alt="Sequence diagram: the agent sends Announce, the controller replies with Query carrying a challenge, the agent sends Report echoing the challenge, the controller sends Ack." width="320"><figcaption><b>Figure 2.</b> The exchange. Only the Report, which echoes a fresh challenge, grants liveness and pins the agent's boot.</figcaption></figure>

A datagram is a 72-byte cleartext header followed by an encrypted body and a 16-byte tag, at most 1,200 bytes in total. The header carries the wire version, message type, network identifier, sender node identifier, a random per-process *boot* identifier, a 16-byte exchange identifier, a sequence number and a key identifier. The whole header is authenticated as associated data.

There are four messages (Figure 2). An agent sends an **Announce** every 2 s. The controller answers with a **Query** containing a fresh random challenge. The agent returns a **Report** that echoes the challenge and carries its telemetry. The controller confirms with an **Ack**.

The rule that gives the protocol its name is that *only an accepted Report proves anything*. The controller stores one challenge per agent and consumes it on the first matching Report, so a Report can be accepted once. An accepted Report *pins* the agent's boot. After that:

- An Announce under the pinned boot with a newer sequence refreshes liveness. It cannot be replayed, because the sequence must advance.
- An Announce under any other boot is a hint, whether it comes from a restarted agent or from a recording. The controller sends that source a Query at once, but changes neither liveness nor the agent's address until a Report answers. A genuine restart is therefore back within one round trip; a recording earns one wasted Query.
- The controller remembers the last eight boots an agent has left and never probes them again. A fresh Announce from the pinned boot cancels a pending probe.

The same reasoning protects agents from recorded controller traffic. A Query names the agent's boot and the newest agent sequence the controller has verified; the agent answers only if that is its current boot and a recent sequence. An Ack names the boot and sequence of the Report it acknowledges, and is accepted once.

The controller records an agent's network address only from a message proven current. Unproven boots are probed at a separate address, so an attacker who can inject datagrams cannot redirect the controller's queries away from the real node.

### 3.4 Keys and forward secrecy

Each agent has its own random 32-byte control key, shared only with the controller. Compromise of one leaf therefore discloses no other leaf's key. All subkeys are derived with HMAC-SHA-256 under distinct labels and are bound to the sender's boot and to the direction of travel, so the two directions never share a keystream and a restart never reuses a nonce. The codec refuses to seal a sequence number twice under one key.

Announce and Query carry only handshake material and are sealed under a subkey of the control key. Each also carries an ephemeral X25519 public key that lives only in process memory. Report and Ack are sealed under a *session* key that mixes the X25519 shared secret with the control key and both boots. A control key that leaks later does not open reports recorded earlier, and an attacker who records a Report cannot use it with the control key alone. Forward secrecy is per process lifetime, not per message.

The controller accepts two keys per agent at once, selected by key identifier, so a key is rotated by adding the new key, moving the leaf, and removing the old one, with no gap. Every header advertises the sender's highest supported wire version under authentication, so a future format can be adopted once both ends support it.

### 3.5 Failure detection and repair

Detection speed is set by one parameter, the stale threshold *T*: a node silent for longer than *T* is flagged. The default is 30 s; the evaluation uses 6 s to stress accuracy. The controller schedules on a 0.5 s grain, so a dead node is flagged between *T* and *T* + 0.5 s after its last accepted message, and the view is published immediately on any membership change.

Accuracy under loss comes from having two independent sources of liveness and from retrying the expensive one quickly. Announces arrive every 2 s and cost one datagram. The Query/Report exchange runs every 2 s and costs a round trip. If a Query goes unanswered the controller re-queries with exponential backoff [14]: after 0.5 s, then 1, 2 and 4 s, and thereafter every 6 s. In the first six seconds of silence a node therefore gets four chances to answer and three to announce. A dead node costs the controller one datagram every 6 s.

Re-querying replaces the pending challenge, which would penalize a link that is slow instead of lossy: the Report for the first Query would arrive after the second was issued and be rejected. The controller therefore keeps the superseded challenge answerable. Accepting a Report for either challenge consumes both, so the one-shot property is preserved.

When a node is flagged, the coordination engine emits a rejoin directive for it and the view shows it as stale with its last-known state. When it returns, one accepted Report clears the flag and the directive.

### 3.6 Radio actions

The daemon creates backhaul interfaces at run time through `nl80211` and configures WPA3-SAE through the supplicant control socket; it never writes the router's wireless configuration and never reloads Wi-Fi. Channel, width and power changes are transactions: capability check, validation of channel, width and power, persisted rollback state, readback, and a watchdog that reverts a change that is not confirmed. On platforms whose driver advertises 802.11s mesh-point mode the daemon can also manage a secured mesh interface; the reference device does not advertise that mode, so that path is capability-gated and unused there.

## 4 Implementation

WantasticMesh is about 12,700 lines of Go with no cgo and no module dependencies outside the standard library, plus about 4,900 lines of tests (193 test and fuzz functions). It cross-compiles to a static Linux/AArch64 binary of roughly 2.8 MB stripped. Netlink, the `hostapd` and supplicant control protocols, and IEEE 1905 topology parsing are implemented directly, so the binary needs no vendor SDK, sysroot or shared library on the device.

State is bounded by construction. The controller holds at most 128 agents in fixed arrays with oldest-entry eviction; a report carries a bounded number of radios and links, and counts are checked before decoding. The datagram hot path does not allocate. Each daemon is a single-threaded event loop over its sockets and a timer.

The installer is a shell script that checks the architecture, verifies the binary's SHA-256, installs a disabled service, and prints the checksum of the wireless configuration before and after to show it did not change. In a stock OpenWrt AArch64 root filesystem, install, upgrade and uninstall each completed cleanly and the upgrade preserved operator settings.

## 5 Evaluation

We ask four questions. How quickly does the control plane form, detect failures and recover? Does loss or delay cause false alarms? Do recorded or forged datagrams change the view? Does the backhaul this control plane manages carry traffic on real hardware?

### 5.1 Method

<figure><img src="fig/testbed.svg" alt="Two testbed topologies: three nodes on one shared segment, and a line where node A forwards between the controller and node B." width="320"><figcaption><b>Figure 3.</b> Testbed topologies. C is the controller; A and B are agents.</figcaption></figure>

**Three-node testbed.** Three unmodified `wmeshd` processes, one controller and two agents, run in separate Linux containers with their own network namespaces. Links are virtual Ethernet segments shaped with `netem` [20] for loss and delay. We use two topologies (Figure 3). In the *shared* topology all three nodes are on one segment and agents discover the controller by multicast, as on a bridged backhaul. In the *line* topology the controller and B are on different segments and A forwards between them, so B is two hops out and every datagram between B and the controller crosses A.

The stale threshold is *T* = 6 s, one fifth of the default, so that accuracy is tested where it is hardest. Each case has a pass bound fixed before the run: 10 s for a node to be verified in the view, and *T* + 5 s for a dead node to be flagged. Times are read from the controller's published view, polled every 0.1 s. The suite is one script, `tools/mesh3-validate.py`, and was run six times; we report the median and the range.

**Hardware.** Two T2 routers (Qualcomm IPQ9574, tri-band, Linux 5.4, QSDK-based OpenWrt) in production use, with the daemon installed additively.

**What this does not measure.** The testbed emulates links, not radios. It establishes control-plane behavior and timing. It says nothing about how long a Wi-Fi association takes to re-form, about airtime, or about multi-hop forwarding performance.

### 5.2 Formation, failure and recovery

| Case | Event | Median (s) | Range (s) | Bound (s) |
|---|---|---:|---:|---:|
| S1 | Mesh forms by multicast discovery | 0.5 | 0.4–0.6 | 10 |
| S3 | Node dies: flagged stale | 5.3 | 5.0–5.6 | 11 |
| S4 | Node restarts: new boot verified | 0.4 | 0.4–0.6 | 10 |
| S5 | Controller restarts: both agents back | 1.5 | 1.1–1.6 | 10 |
| S8a | Node partitioned: flagged stale | 5.6 | 5.4–6.4 | 11 |
| S8b | Partition heals: node fresh, same boot | 0.8 | 0.4–1.2 | 10 |
| L1 | Two-hop line forms through relay | 0.4 | 0.4–0.6 | 10 |
| L2 | Relay daemon hangs: relay flagged | 5.5 | 5.4–5.5 | 11 |
| L3 | Relay daemon resumes: fresh again | 0.3 | 0.2–0.4 | 10 |
| L4 | Relay node cut off: both flagged | 4.8 | 4.7–4.9 | 11 |
| L5 | Relay node returns: both fresh | 0.9 | 0.8–1.0 | 10 |

*Table 1. Control-plane formation and recovery times on the three-node testbed, T = 6 s, over six runs. Every run met every bound.*

Table 1 gives the timed cases. Formation and re-verification take well under two seconds because a new boot is challenged the moment it announces. Detection tracks the configured threshold: a dead or partitioned node is flagged *T* after its last accepted message. The table times detection from the moment of the fault, which falls up to a second after that message, so the figures sit a little under *T*. When a node dies, the engine emits a rejoin directive for it (S3b) while the surviving node's reports continue uninterrupted (S3c); when it returns, the directive is withdrawn.

The line topology separates the daemon from the data path. When the relay's daemon is frozen but its kernel keeps forwarding (L2), the relay is flagged and the node behind it keeps reporting through it: a control-plane fault on a relay does not take its subtree out of the view. When the relay node itself is cut off (L4), both it and the node behind it are flagged within the bound, and both return without restarts when the link is restored (L5).

### 5.3 Loss and delay

| Case | Condition | Result |
|---|---|---|
| S2 | No impairment, 30 s | View age stayed under 1 s |
| S6 | 30% loss each way, 60 s | No node flagged in any run |
| S7 | 150 ± 50 ms delay each way, 30 s | No node flagged in any run |
| L6 | Second hop: 25% loss, 40 ms, 45 s | No node flagged in any run |

*Table 2. Accuracy under impairment, T = 6 s. A flag here would be a false alarm, since no node was stopped.*

No impairment case produced a false alarm in any run (Table 2). To measure the retry policy on its own, we ran a soak with both agents alive and counted stale flags in the controller log, comparing the shipped backoff against an otherwise identical build that retries only every 6 s.

| Loss each way | Policy | False flags | Sequence advance |
|---:|---|---:|---:|
| 30% | Fixed 6 s retry | 0 | 773 |
| 30% | Backoff from 0.5 s | 0 | 1,121 |
| 40% | Fixed 6 s retry | 2 | 744 |
| 40% | Backoff from 0.5 s | 1 | 968 |

*Table 3. Ten-minute soak per row, two live agents (1,200 node-seconds), T = 6 s. A false flag is a live node reported stale. Sequence advance counts authenticated agent messages accepted.*

Table 3 shows the effect. With backoff the controller accepted 45% more agent messages at 30% loss and 30% more at 40%, because a lost Query or Report is retried in half a second instead of six. Neither policy raised a false flag at 30% loss. At 40% loss each way, with a threshold of only three announce intervals, the fixed policy raised 2 false flags and backoff raised 1. A ten-minute soak is too short to rank the two policies on rare false alarms; what it shows is that fast retry does not buy its extra reports with extra alarms. At the default threshold of 30 s a false flag needs fifteen consecutive announces and every retry to be lost.

### 5.4 Impostors and replay

Four cases attack the view from a fourth container on the shared segment. An impostor that claims a live node's identifier with a wrong key (S9) and a node whose identifier is not configured (S10) are both ignored: the view kept exactly two nodes, the real node's boot was unchanged, and its reports kept arriving at its real address.

For replay, we captured every datagram a live agent sent the controller over 12 s. In S11 the agent was then restarted and, once its new boot was verified, the recording was replayed at the controller for 15 s from the attacker's address. The view kept the new boot and the real agent kept reporting. In S12 the agent was killed and its own most recent traffic replayed continuously for 30 s. The dead agent was flagged in a median of 5.2 s, in line with the 5.3 s measured with no attacker (S3). Recorded traffic can neither roll a node back nor counterfeit liveness.

### 5.5 Backhaul on hardware

On the two routers, a leaf station interface created by the daemon associated to the root's backhaul BSS on 6 GHz with a 160 MHz channel under WPA3-SAE with protected management frames. Both ends confirmed the association, at −44 dBm. The link negotiated 802.11be (EHT) with four spatial streams and reported a receive physical rate of 6,376 Mbit/s, which no 802.11ax mode at that width reaches.

Because the routers also share a wired network, association alone does not show that traffic used the radio. We assigned addresses that exist only on the backhaul interfaces and captured on the wired and wireless interfaces at once: 20 of 20 probes crossed the radio with no loss and a round trip near 5 ms, and none appeared on the wire. With the link up, the controller's view showed it as a measured backhaul link and the engine emitted no heal directive.

These results were recorded with the daemon's earlier radio adapters; the current dependency-free adapters speak the same interfaces and pass their own tests but have not yet been re-run on the devices. The root-side backhaul BSS was provisioned by hand.

### 5.6 Tests and simulation

All packages pass `go test`. Protocol tests cover tampering with ciphertext and header, wrong keys and senders, version rejection, nonce reuse, replay of each message type across restarts of either side, challenge expiry and retry, key-rotation overlap, session-key separation, and fuzzed decoder input. A discrete simulator drives real protocol objects through loss, duplication, reordering, partition and merge, simultaneous reboot, and a 128-node network.

## 6 Limitations and Future Work

**No radio recovery times.** The testbed has no radios. The time for a backhaul association to re-form after a node or link fails on hardware is not measured, and it will add to every recovery figure in Table 1.

**Hardware coverage.** Hardware evidence is one two-node link, recorded with earlier adapters. A four-node diamond with an alternate path and a multi-hop chain are the next experiments, with goodput, latency tails and outage time under load.

**Root backhaul lifecycle.** The controller does not yet create or persist the root's backhaul BSS, so a root reboot needs manual provisioning. This is the largest gap in unattended self-healing.

**Wireless credentials.** The backhaul passphrase is still derived from one network-wide key, so one compromised node exposes the wireless data plane of the others. Per-node backhaul credentials are future work.

**Controller as a single point.** There is one controller. Agents keep forwarding and keep their backhaul associated without it, but nothing recomputes directives until it returns. Controller election is not designed.

**Denial of service and dishonest nodes.** There is no per-source rate limit on the control port, and a node with a valid key can misreport its own telemetry.

**Directives are computed, not yet enforced.** Channel and heal directives are published by the controller; automatic application by agents remains gated behind per-device validation of the radio transaction path.

## 7 Conclusion

A mesh control plane can be small, inspectable and safe to add to a production router. Requiring a fresh challenge before granting liveness or identity makes replay and impersonation ineffective without persistent state, and pairing cheap announcements with fast-retried challenges detects failures at the configured threshold without mistaking loss for death. On a three-node testbed every one of 21 validation cases passed in every run, with formation and rejoin in about a second and detection tracking the threshold. The remaining work is on the radio side: automating the root backhaul and measuring recovery on hardware across more than one hop.

## Availability

WantasticMesh is MIT-licensed. The source, the validation suite (`tools/mesh3-validate.py`), the raw results (`docs/validation/mesh3-results.json`) and this paper's source are in the project repository at https://github.com/kmoz000/mesh. Linux, the router firmware, the Wi-Fi driver, `hostapd` and `wpa_supplicant` are separate works under their own licenses.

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

[18] Wi-Fi Alliance. Wi-Fi EasyMesh Specification.

[19] D. Harkins. Simultaneous Authentication of Equals: A secure, password-based key exchange for mesh networks. In *Proc. SENSORCOMM*, 2008.

[20] S. Hemminger. Network emulation with NetEm. In *Proc. linux.conf.au*, 2005.

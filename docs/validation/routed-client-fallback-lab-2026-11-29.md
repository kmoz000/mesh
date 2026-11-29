# Three-address routed client fallback: isolated data-plane proof

The live relay virtual-client attempt reached relay `.2` but not root
`10.98.98.1`. Its packets hit relay's final FORWARD reject, and root's route
back to the shared `192.168.200.0/24` client address selected its own on-link
`br-lan`. A working router-to-router backhaul and relay DHCP lease therefore
do not establish client forwarding. A read-only root UCI check found DHCP
`start=2, limit=250` on `.1/24`, or configured pool `.2–.251`; relay local
DHCP uses `.3–.251`. The pools overlap on `.3–.251`, and root's configured
pool includes relay's `.2` gateway. This is an address-collision risk, not
proof an active lease collided.

An isolated Linux namespace lab models root, relay and a downstream client
with two routed veth links. It does **not** model QSDK Wi-Fi or prove the live
forwarding path. The [script](../../tools/routed-client-lab-inner.sh) and
[retained result](evidence/routed-client-lab/result.txt) have SHA-256
`fdcd4ce964b35c46fef01ba5c94031c958eb98e165a336d241c038e6f01e591c`
and `88c0918bef279b1c5c463068e4c8b9ca264f0e5b5e338b1e8241a0052eaff24d`,
respectively. Reproduce with `tools/routed-client-lab.sh` in a disposable
privileged Docker container; it never touches the T2s.
Both client directions explicitly bind the ping source address, and root
binds its backhaul source for the reverse test.

| Case | Namespace traffic result | Meaning |
| --- | --- | --- |
| Shared `192.168.200.0/24`, relay FORWARD rejects | Client reaches relay; root ping fails | Local LAN service does not prove backhaul forwarding. |
| Exact relay FORWARD permits client, no root return route | Root ping still fails; root route chooses its local LAN | An outbound firewall rule alone does not repair return traffic. |
| Exact client `/32` via relay backhaul | Client reaches root; withdrawal breaks it again | A host route can preserve an IP only while ownership and withdrawal are exact. |
| Distinct relay `192.168.201.0/24`, scoped FORWARD and root return route | Client reaches root and root reaches client; route withdrawal breaks client path | A routed 3-address fallback can work without four-address bridging in this model. |

`internal/routedclient.Build` returns a root return-route plan only after fresh,
exact peer and 3-address association evidence, distinct non-overlapping root,
relay and backhaul prefixes, separate DHCP authorities, enabled forwarding,
verified firewall policies in both directions and no conflicting root route.
It derives the prefix and next hop from observed inputs; it contains no Wi-Fi
generation, width, radio-count or MLO threshold. It does not apply routes.
Its tests explicitly refuse the current shared root/relay client prefix even
if a `/32` lab route could reach one client: two DHCP authorities in that
prefix have overlapping configured pools and no verified common lease owner.
Tests also
reject stale association, missing peer,
blocked firewall, duplicate DHCP prefix and conflicting route ownership.

**Deployment limits:** Distinct subnets are L3, so same-LAN broadcast and
discovery do not cross nodes automatically. A client roaming between root and
relay would need address continuity or DHCP renewal, which may interrupt
sessions. Per-client `/32` routes retain a shared address but require fresh
authenticated client ownership, a unique non-colliding DHCP lease, and atomic
route withdrawal on roam; current runtime telemetry cannot provide those
proofs. NAT could hide relay clients
behind the backhaul address, but would lose per-client address identity and
inbound reachability, so this lab does not choose it. No forwarding policy or
route was installed on either T2. A live opt-in rollout would require
guarded firewall/route ownership, exact client traffic and rollback trials,
and the separate physical-client and wired-failover release gates.

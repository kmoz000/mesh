# Adaptive node paths: deterministic design and release gates

The present T2 release repairs its configured backhaul association. It does
**not** yet choose an alternate mesh parent, install a new forwarding route, or
prove client traffic during a parent change. Controller channel and heal plans
are mostly status output. A weak-link plan previously reached an untargeted
802.11v request; the next candidate rejects runtime requests without a verified
target BSS and makes steering opt-in.

The new `coord.PlanParents` is a pure proposal engine. It has no radio or route
side effects. Tests cover stale and unverified edges, metric changes,
partitions, flaps, deterministic ties, retained-parent cycles, and 128-node
chains. It must receive verified node identities and calibrated costs before
its proposals can be connected to the live controller.

## Research basis

- [IEEE 802.11s tutorial](https://www.ieee802.org/802_tutorials/06-November/802.11s_Tutorial_r5.pdf): mesh path selection can use airtime rather than hop count alone.
- [RFC 7181](https://datatracker.ietf.org/doc/html/rfc7181): directional link metrics and current symmetric-neighbor state matter for shortest paths.
- [RFC 7779](https://datatracker.ietf.org/doc/html/rfc7779): directional airtime is a candidate wireless path metric; it is experimental and requires actual measurements.
- [RFC 6719](https://datatracker.ietf.org/doc/html/rfc6719): additive path cost with a switch threshold reduces parent churn; missing link metrics cannot become a preferred path.
- [RFC 6550](https://datatracker.ietf.org/doc/html/rfc6550) and [RFC 8966](https://datatracker.ietf.org/doc/html/rfc8966): loop prevention is a separate invariant from minimizing cost.

These are design references, not a claim that wmeshd implements the named
protocols or inherits their performance.

## Required path transaction

1. Authenticate and freshness-check each node Report. Resolve every candidate
   BSSID to one verified node identity. Reject collisions and unverified MAC
   prefixes. Require corroborating peer evidence and a reachable parent;
   today's `LinkBidirectional` bit is set from local station association and
   does **not** by itself prove the reverse data path.
2. Compute a rootward, loop-free path over the verified graph. Use an additive
   cost in bounded integer units. Include latency or airtime only when they are
   measured; unknown values make a candidate ineligible. Choose the same
   path regardless of report order.
3. Keep a healthy current parent unless the alternate improves cost by a
   defined margin for a hold interval. Bypass hold-down only when the current
   path is unusable. Never select a child or an ancestor that would make a
   cycle. Rate-limit attempts and preserve an independently verified fallback.
4. Carry a versioned, session-authenticated target directive in an extended
   controller Ack following a fresh Report, with a directive ID, target node
   and BSSID, and bounded trial time. A later Report must acknowledge the
   outcome; the existing Ack only confirms the Report and is not proof of a
   completed path change. Gate v3 wire messages by proven peer capability so
   v2 nodes can coexist. The agent validates SSID, AKM, BSSID, operating class,
   channel, upstream reachability and route ownership before changing its
   association. It applies with a local rollback timer, verifies forwarding,
   then commits or restores the prior parent even if controller contact fails.
5. Record decision inputs, reject reason, selected target, command generation,
   acknowledgment, association, route state and end-to-end packet outcome.
   Run synthetic adversarial graphs first, then a real three-node alternate
   parent test with source-bound traffic and independent management.

QSDK schedules airtime on each radio. When qualifying a capacity change, read
the radio's configured limit and the active group's and peer's limits under
`qsdk_tdma.radios[]` in daemon status. Pair the peer MAC and BSSID with the
measured path. On the T2, an existing group kept its 30 Mbit/s limit after
the radio reported 5000 Mbit/s. A new AP and station brought up after the
change reported the higher peer quota and carried gigabit TCP. The service
sampler still requires bidirectional transfers to measure path performance.
[Native WDS trial](../validation/t2-native-wds-capacity-root-2026-11-29.md)

The 902-byte neural model remains advisory: the
T2 driver omitted required duration counters in all 900 captured samples,
so none of 893 full windows qualified. Its current rate feature also saturates
above about 2.4 Gbit/s. It must be schema-versioned, retrained with complete
or deliberately reduced inputs, calibrated on held-out T2 devices and time
windows, and run in shadow mode before it can influence a path score. It may
never bypass identity, freshness, reachability, loop or rollback gates.

The release gate is a router with a real alternate parent and a client path:
parent loss and recovery, traffic continuity, latency tails, route-loop check,
rollback and repeated flap trials. A two-router backhaul cannot qualify an
automatic alternate-parent feature.

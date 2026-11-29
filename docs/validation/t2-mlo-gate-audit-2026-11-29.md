# T2 MLO gate audit, 29 November 2026

This is a read-only inventory of the two live routers. No radio, bridge,
supplicant, route, or daemon setting was changed. The root retained boot ID
`f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35`; the relay retained boot ID
`ca6c9a17-1b59-4e82-9844-dee69d2c5a70`.

| Device | Live single-link path | MLO state |
| --- | --- | --- |
| Root `.38` | `wmbh0` at 6595 MHz/160 MHz is UP and on `br-lan`. `wmbh1` is UP at 5745 MHz/80 MHz. | `wmmld0` is UP but has no bridge master. `wmml1` is a DOWN AP link at 5745 MHz/80 MHz and `wmml3` is a DOWN AP link at 5955 MHz/160 MHz; both are slaves of `wmmld0`. `wmml2` is absent. These are retained VIFs, not an active two-link BSS. |
| Relay `.39` | `wmbhsta0` is the UP 6595 MHz/160 MHz managed station with `10.98.98.2/30`. | `wmbhmld0` exists but is DOWN with NO-CARRIER. `wmbhml0`, `wmbhml1`, and `wmbhml2` are absent. There is no associated MLO link to survive a fault. |

The current root links span 5 GHz/80 MHz and 6 GHz/160 MHz. A two-link
throughput result cannot be inferred from either link's reported PHY rate, and
a 320 MHz result cannot be inferred from this 160 MHz operating state.

The [28 November root rearm](t2-crossband-root-rearm-outage-2026-11-28.md)
created two VIFs and attached the MLD parent; host access to both routers then
failed until its local watchdog removed the BSSes. The exact failing step was
not isolated. Earlier [BSS-only windows](t2-candidate21-mlo-bss-resume-2026-11-27.md)
kept the original link alive but did not produce a relay MLO association.
An [over-the-air capture](t2-candidate21-mlo-5955-monitor-2026-11-28.md)
proved the 5955 MHz MLO beacon, while the relay's scan of its working 6595 MHz
station did not list the trial SSID. The active single-link station is
platform-owned, so the daemon correctly refuses to tear it down for promotion.

## Next reversible qualification sequence

1. Establish a host-reachable management path independent of the relay
   overlay and prove it remains reachable through an AP outage. Keep a
   router-local watchdog armed before each radio change. This condition is
   presently unmet; the [host route audit](t2-mlo-management-route-audit-2026-11-29.md)
   found both router management IPs on `utun0` and the apparent Ethernet
   forward on `utun5`. Ethernet addresses shown by router-side SSH do not
   prove independent host access.
2. Isolate VIF creation, MLD bridge attachment, and BSS activation in
   separate guarded windows with 100 ms **source-bound** traffic probes. Use
   the existing `root-ap mlo-preflight` and a boot- and ifindex-bound creation
   receipt; the read-only preflight must pass on the exact current radio and
   bridge state before a BSS command. Restore each stage before the next.
3. Preserve the working 6595 MHz station while testing. Prove a disjoint
   forwarding fallback and exact STA ownership before a guarded relay MLO
   association attempt. Confirm both MLO links connected at nonzero
   frequencies and simultaneous positive data-packet deltas. Check relay
   scan visibility and the 6595 MHz MLO beacon on air if association fails.
4. Only after the two-link baseline forwards traffic, disable one owned AP
   link under the local guard. Measure external client traffic and 100 ms
   source-bound probes throughout fault, survivor period, and restore. Record
   per-link and aggregate goodput, p50/p95 latency, maximum outage, routes,
   selected uplink, and rollback result for every trial. Repeat the published
   [hardware gates](t2-qualification-gates.md), including the longer fault.

The sequence derives expected links, radios, widths, and interfaces from the
live capability and ownership receipts. It must not require every deployment
to have MLO, two radios, or 320 MHz.

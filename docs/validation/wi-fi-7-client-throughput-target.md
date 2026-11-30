# Same-room Wi-Fi 7 client throughput target

The product target is **2.0–3.8 Gbit/s delivered IP throughput** to a nearby
2×2 Wi-Fi 7 client when the client, AP and regulatory environment support a
320 MHz 6 GHz channel. This is one qualification scenario, **not a static
protocol threshold, a wmesh measurement or a release claim**. Intel lists
5.8 Gbit/s as the maximum PHY speed of a 2×2 320 MHz
BE200 client [in its specifications](https://www.intel.com/content/www/us/en/products/sku/230078/intel-wifi-7-be200/specifications.html).
PHY rate is not TCP or UDP goodput. The existing T2 router-to-router 160 MHz
backhaul measured 1.41–1.61 Gbit/s with eight TCP streams; the guarded 320 MHz
backhaul trial did not improve reliably and later disconnected. Neither result
is a 2×2 client measurement.

On 30 November, the existing four-chain T2 station negotiated exactly two spatial streams in each direction on the 160 MHz AP. The AP peer table confirmed the negotiation, and counters observed two-stream traffic in both directions. With receive steering on both routers, TCP reached 1.916 Gbit/s up and 1.874 Gbit/s down in separate runs, at loaded p95 RTT of 15.3 and 15.1 ms. Neither direction met the joint 2 Gbit/s and 10 ms target. This station-to-router measurement adds a two-stream hardware result. The 320 MHz consumer-client and wired-server scenario is still open. [Matched measurements and firmware counters](evidence/t2-two-stream-qualification/README.md)

The protocol must derive usable bands, channel widths, radio count, MLO
participation, AP ownership and candidate security from current capability
and association reports. A Wi-Fi 6 single-radio node, a Wi-Fi 7 dual-radio
node, and a node with or without MLO have different attainable goodput and
airtime costs. The 320 MHz scenario does not authorize a width change on a
node that lacks capability, regulatory eligibility, or a stable link.

Qualify three paths separately:

1. **Client → root AP → wired test server:** same-room 2×2 client, actual 320
   MHz association, 5/10 GbE server path and no slower intermediate port. The
   2.0 Gbit/s floor and 3.8 Gbit/s stretch target apply here first.
2. **Client → relay AP → wireless backhaul → root → wired server:** record
   client-link and backhaul-link throughput, airtime and retries separately.
   When both hops share a radio/channel, this path consumes airtime on both
   transmissions and may be slower than the direct root path. A dedicated
   backhaul or qualified multi-link path must prove any improvement.
3. **Client → leaf → relay → root → wired server:** report actual multi-hop
   goodput and p50/p95/p99 latency; do not project the direct-link target
   across two wireless forwarding hops.

For each path run at least five 30-second source-bound TCP tests in both
directions, using one and eight streams, and a concurrent low-rate latency
probe at 100 ms intervals. Record receiver goodput distribution, TCP
retransmits, packet loss, latency tails under load, actual channel width,
MCS/NSS where exposed, PHY rate, radio airtime/retries, and CPU/IRQ use at
client, AP and server. A 5/10 GbE wired baseline must exceed the target before
the wireless result can be interpreted. Repeat after a roam and a parent
failover; compare time to recover client traffic, not just association.

The current two T2 routers have no attached 2×2 test client or external wired
server in the captured evidence. Those endpoints are needed to measure the
direct and client-through-relay paths. A third router is needed for the
leaf → relay → root path, and a fourth for an alternate-parent diamond. The
320 MHz profile is not production-qualified on the current T2 pair.

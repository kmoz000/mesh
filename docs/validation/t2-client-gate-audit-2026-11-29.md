# T2 client throughput and roaming gate audit, 29 November 2026

This is a read-only inventory. No client association, router radio, cable, or
route was changed. It does not establish a client throughput or roam result.

| Endpoint | Observed state | Qualification consequence |
| --- | --- | --- |
| Root `.38` | `wmbh0` lists the relay backhaul STA `00:03:7f:12:1b:1b`. `wmbh1` and the four queried client AP BSSes (`ath0`–`ath3`) list no stations. | The existing 1.4–1.6 Gbit/s router-to-router run cannot be called client goodput. |
| Relay `.39` | Queried client AP BSSes `ath0`, `ath1`, and `ath3` list no stations. `eth1` reports carrier `0`; the wired-client test port has no carrier evidence. | There is no associated relay client for a roam or downstream throughput run. |
| Workspace host | `system_profiler` reports its Wi-Fi radio on 802.11ax, 5 GHz/80 MHz, with a 720 Mbit/s current transmit PHY rate. Routes to both T2 overlay addresses select `utun0`, not the host Wi-Fi interface. No T2 client AP lists this host as a station. | The host is not a verified T2 client or a wired server. Its PHY rate cannot substantiate a 2–3.8 Gbit/s Wi-Fi 7 client target. |

The [client throughput runner](../../tools/client-throughput/README.md) and
[roam analyzer](../../tools/client-roam/README.md) already reject missing real
client/probe evidence and preserve raw captures. No runner defect was found in
this audit. Their Linux `iw` association readback does not apply to this macOS
host. A synthetic client, router-side `iperf3`, or tunnel path is not a
substitute for a source-bound physical client-to-wired-server measurement.

## Exact field sequence

1. Attach a physical client to a T2 client BSS. Record its actual BSSID,
   chipset, driver, band, operating width, spatial streams, security, and MLO
   membership. Corroborate the client association in the owning T2 hostapd
   station table. Derive expectations from those live capabilities; do not
   assume Wi-Fi 7, 320 MHz, MLO, or two radios.
2. Attach an independent wired `iperf3` server beyond the intended forwarding
   path. Verify its Ethernet carrier and run the raw 30-second wired baseline
   specified in the throughput runner. The baseline must exceed the scenario
   target and must not traverse `utun0` or another overlay.
3. Run `tools/client-throughput/measure.py` on the associated Linux client for
   direct-root and client-relay paths separately. Retain all twenty 30-second
   one/eight-stream, both-direction runs per path, the 100 ms source-bound
   probes, pre/post BSSID reads, and server logs. Report receiver goodput and
   loaded p50/p95/p99 latency with failures included.
4. With both APs visible to that same client, run `tools/client-roam/watch.py`
   and `tools/t2-probe` on one client boot, induce at least ten actual BSSID
   changes per capability/security/path condition, then use
   `tools/client-roam/analyze.py`. Preserve AP and server timestamps and
   distinguish BSSID roam from same-BSSID reconnect or node parent switching.

The current pair lacks a verified client, a wired server on the forwarding
path, and relay Ethernet carrier. The result remains an open hardware gate.

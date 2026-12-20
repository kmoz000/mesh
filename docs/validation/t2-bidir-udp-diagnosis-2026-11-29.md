# T2 bidirectional traffic diagnosis, 29 November 2026

This bounded router-to-router experiment tested whether the large bidirectional TCP asymmetry on the installed `22c49f1` candidate also appeared with UDP. It used the same 6 GHz backhaul endpoints as the [loaded comparison](t2-22c49f1-loaded-comparison-2026-11-29.md). No radio, scheduler, daemon, or persistent firewall setting was changed. A separate guarded, exact UDP/5201 INPUT rule was present only for the UDP ladder and removed immediately afterward.

## Preconditions and method

- Root `10.255.255.38`/`10.98.98.1` boot ID `f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35`; relay `10.255.255.39`/`10.98.98.2` boot ID `ca6c9a17-1b59-4e82-9844-dee69d2c5a70`. Both `/usr/sbin/wmeshd` SHA-256 values were `921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647` before and after.
- Root AP `wmbh0` and relay STA `wmbhsta0` used `wmesh-bh`, channel 129, 6595 MHz, 160 MHz width, center 6665 MHz. Root hostapd reported relay `00:03:7f:12:1b:1b` as `AUTHORIZED`; relay WPA reported `COMPLETED` with AP BSSID `02:03:7f:12:dd:df`. Root route to `10.98.98.2` selected `br-lan`; relay route to `10.98.98.1` selected `wmbhsta0`.
- Root QSDK TDMA cfg and UCI both read `1 0 5000 10 0 10`. The earlier TDMA trial guard was closed before testing. Root iperf3 3.10.1 already listened on TCP/5201. UDP/5201 was initially rejected because only TCP/5201 had an INPUT allowance. A guarded 180-second temporary rule allowed only relay `10.98.98.2` to root `10.98.98.1`, ingress `br-lan`, UDP destination port 5201. Its independent guard reported `stopped=udpladder29`; `iptables -C` then confirmed the exact rule absent, while the original TCP allowance remained.
- The relay ran `iperf3 -c 10.98.98.1 -B 10.98.98.2 -p 5201 -P N --bidir -t 15 -J`, with `N=1,4` for TCP. UDP used `-P 1 -u -b 200M`, `400M`, then `600M`, each with `--bidir -t 15 -J`. `-b` is the requested rate in **each** direction; measured UDP rate and receiver loss are reported separately below.
- Source-bound ICMP probes ran on both routers every 100 ms with one-second reply wait. The initial 75-second traces covered TCP P1 but ended before TCP P4; fresh 70-second traces covered all three UDP cases. All four traces had valid timing and zero scheduler misses, late replies, and lost ICMP packets. TCP P4 therefore has no paired latency trace.

## Results

| Case, 15 seconds | Relay to root | Root to relay | Receiver UDP loss, relay to root / root to relay |
| --- | ---: | ---: | ---: |
| TCP bidir, 1 stream each | 882 Mbps | 531 Mbps | — |
| TCP bidir, 4 streams each | 1,244 Mbps | 241 Mbps | — |
| UDP bidir, 200 Mbps requested each | 200 Mbps | 200 Mbps | 551/258,965 (0.213%) / 435/259,035 (0.168%) |
| UDP bidir, 400 Mbps requested each | 400 Mbps | 400 Mbps | 3,441/517,926 (0.664%) / 1,780/518,211 (0.343%) |
| UDP bidir, 600 Mbps requested each | 417 Mbps | 414 Mbps | 1,220/539,950 (0.226%) / 438/535,991 (0.082%) |

The UDP figures are iperf3 `end.streams[].udp` results mapped by its `sender` flag: `true` is the relay-originated flow; `false` is the root-originated flow. For the 600 Mbps request, iperf3 itself delivered only about 417/414 Mbps. Its low loss at that actual rate is **not** evidence that the MAC can carry 600/600 Mbps, or that 417/414 Mbps is the PHY ceiling. The UDP observations do show much smaller direction imbalance than TCP at achieved 200/200 and 400/400 loads. TCP P4 reproduced the reverse-direction collapse seen in the earlier candidate comparison, despite zero TCP retransmits reported in its stream summaries. These short, sequential runs cannot locate whether TCP flow control, host stack, driver scheduling, or another component causes it.

The UDP load probes sent and received 700/700 each, zero loss, with whole-trace RTT p50/p95/p99 of 1.808/2.930/3.751 ms root-to-relay and 1.648/2.941/4.016 ms relay-to-root. In the middle 12 seconds of the 600 Mbps request, each direction had 120 probe replies; p99 RTT was 2.775 and 2.478 ms respectively. RTT is round-trip, and the time windows align to iperf3's whole-second timestamps, so boundaries are approximate. The initial TCP traces likewise had 750/750 replies each with zero loss. There was no path loss or recovery event in this experiment.

After the ladder, both executable hashes and boot IDs were unchanged; root TDMA cfg remained enabled with the original tuple; root hostapd still reported the relay as authorized; relay WPA still reported `COMPLETED`; and the temporary UDP firewall allowance was absent. TCP P4 completed without an iperf3 error, but its interval lacks a concurrent ICMP trace. This is a single-link router-to-router diagnosis. It does not measure client goodput, roaming, MLO survival, failover, or maximum achievable throughput, and it does not substantiate a 2–3.8 Gbit/s client claim.

Raw iperf3 JSON and four complete source-bound probe JSON files are committed under [`raw/`](../../raw/); their SHA-256 values are in the adjacent [manifest](t2-bidir-udp-diagnosis-2026-11-29.sha256). The failed pre-rule UDP attempts are described above and were not used in the ladder results.

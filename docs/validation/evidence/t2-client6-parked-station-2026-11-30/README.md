# 6 GHz client admission during a guarded relay handoff

The root AP stayed at 6595 MHz with 160 MHz bandwidth. Before the handoff it authorized the incumbent SAE/PMF peer `00:03:7f:12:1b:1b`. The proposed independent client address was `06:03:7f:12:1b:1b`. Relay control used authenticated wired SSH from 192.168.24.250 to 192.168.24.252. Root control used an independent management session.

In the first attempt, the guard failed its station identity check and restored service. The observer recorded wmbhsta0 at ifindex 121 before the attempt and ifindex 305 after rollback, with its original MAC. Rollback included a backhaul teardown path, so those readings cannot identify which action removed the original interface. The root AP again reported the original peer AUTHORIZED and MFP. The relay's source-bound recovery ping succeeded in 1.667 ms. The original boot and root wireless configuration digest matched, and the temporary root IP and listeners were removed. The proposed separate client never associated and no benchmark traffic ran during this attempt.

In a second preflight the guard checked immediately after stopping procd and found wmbhsta0 still present at ifindex 305. It restored service before creating csta6 or attempting private authentication.

## Fresh station in the released radio slot

A subsequent guarded attempt explicitly removed the daemon-owned station after parking the daemon. The vendor driver admitted a new, ordinary managed station named `csta6` on phy3 with ifindex 306 and the requested MAC `06:03:7f:12:1b:1b`. The client did not complete SAE within its 20-second window. At the AP, all 125 one-second polls for that MAC returned `FAIL`. This sampling cannot exclude shorter events between queries. No private client IPv4 route existed and the throughput runner exited before sending payload.

During restoration a root source-bound ping initially had two misses. Later the AP reported the original client authorized with management frame protection and the repeat ping from 10.98.98.1 to 10.98.98.2 succeeded twice (2.271 and 1.788 ms). The original AP/PHY settings and wireless configuration digest matched their initial readbacks. The root private bridge address, firewall exceptions and listeners were removed. The AP configuration read `sae_pwe=2` and `ieee80211w=2`. The failed client's PWE mode was not recorded by the helper, so the timeout alone cannot establish why association failed.

## Controlled SAE password-element check

The corrected helper queried the fresh station's password-element setting, received `sae_pwe=0`, then set and verified `sae_pwe=2` before joining. The incumbent station and root AP were configured for 2. The candidate moved from SCANNING to ASSOCIATING, reported DISCONNECTED at sample 13, then returned to ASSOCIATING through the 20-second limit. The same AP still returned `FAIL` in all 125 one-second observations of the candidate, including the 80 checks collected by the end of the join attempt. These are hostapd station-table queries; they do not reveal which authentication frames were transmitted or received.

On restoration the controller independently observed the original peer AUTHORIZED and MFP, and both source-bound recovery pings succeeded (1.845 and 1.949 ms). The `198.18.96.1/30` test address, its source-MAC-scoped firewall exceptions, and listeners 5202–5205 were absent. The candidate never acquired `198.18.96.2`. No throughput or loaded latency observation was possible for the independent client identity. The experiment made no AP channel, width, power or queue changes.

## Root authentication diagnostics

The root's retained system log covers the corrected H2E attempt. It records the incumbent's disconnection at 09:30:28.454581 UTC and its return at 09:31:09.411833 UTC with a completed pairwise key handshake. Neither station MAC appears between 09:30:28.454626 and 09:31:09.372307 UTC. The candidate MAC does not occur anywhere in the retained log or in the current kernel message buffer. These sources establish successful recording of the incumbent lifecycle and leave the candidate's AP-side rejection reason unknown.

The running AP had empty hostapd allow and deny lists, driver `get_maccmd:0`, and no explicit MAC ACL directive in its generated configuration. Its existing interface offered only Ethernet packet capture (`tcpdump -p -i wmbh0 -L`), and no monitor interface was present. The existing hostapd control socket accepted a private subscriber's `LEVEL 1` command. The AP-wide log level remained INFO before and after. The companion observer emits fixed event names, station identities and numeric reason/status fields; it does not request radio reconfiguration or write raw frame contents.

The relay then requested a distinct VIF using the vendor `wlanconfig` create-at-address option with the original station absent. The command returned success but no `csta6` netdev or matching firmware VDEV creation receipt appeared. The relay restored the incumbent before credential use. The root's private event subscriber recorded the original disconnection and reconnection and zero candidate events. The subscriber flushed its buffered lines together at exit; use the retained AP system log for event time. It recorded `AP-STA-DISCONNECTED` at 09:41:44.602879 UTC and `AP-STA-CONNECTED` at 09:42:04.903126 UTC. All 125 candidate station-table polls returned FAIL. Post-restore source-bound ICMP replies took 2.747 and 2.931 ms.

## Dedicated client role using the original station address

A further attempt parked the daemon and removed its existing station before creating ordinary three-address `csta6` without changing its MAC. The trial required the firmware VDEV's address to match the permanent radio MAC `00:03:7f:12:1b:1b`. The freshly allocated firmware VDEV instead had `06:03:7f:12:1b:1b`. The relay verified event ordering by measuring the approximate 4.60 s difference between kernel message timestamps and boot uptime. It restored immediately before supplying credentials, assigning the private route or running iperf.

Root observations confirmed that the original station's authorization went away. Its later protected reconnection occurred during restoration. The runner required the relay daemon and original VIF to be absent, a new direct client VIF and source-bound `198.18.96.2/30`, plus a fresh AP authorization before it could transmit. Those conditions never coincided. The original protected service was restored and both verification pings succeeded; the temporary address, rules and listeners were removed.

## Measured, separately authenticated T2 client role

A final admission used the driver-assigned MAC, accepted only when firmware and Linux agreed. This time both reported the permanent MAC `00:03:7f:12:1b:1b` on the dedicated unbridged, three-address station `csta6` (ifindex 333). The daemon and incumbent station were absent. The root observer recorded the preceding deauthorization of the incumbent, followed by a new SAE/PMF authorization with connection age reset. The measured traffic used the new source `198.18.96.2` via csta6 to the root server at `198.18.96.1`. All three full-sized source-bound ICMP probes passed.

| Direction | Receiver payload | Common elapsed | Goodput | Loaded ICMP p95 | Replies |
| --- | ---: | ---: | ---: | ---: | ---: |
| Dedicated client to AP | 1,290,164,344 bytes | 8.22 s | 1.2556 Gbit/s | 4.390 ms | 82/82 |
| AP to dedicated client | 1,797,092,528 bytes | 8.05 s | 1.7859 Gbit/s | 8.224 ms | 81/81 |

Each direction used four source-bound iperf3 processes with two TCP streams apiece. The denominator spans all processes on the station's common boot clock. The AP vendor peer table reported EHT160 and 4×4 spatial streams. Frequency, width and stock RX steering stayed unchanged. This measures the relay T2 operating as an ordinary client, using its permanent MAC in a new association. It does not measure a third client device or simultaneous mesh-plus-client service.

The original daemon and protected mesh association returned and the private endpoint and rules were removed. The root source-bound recovery ping succeeded twice (1.868 and 1.956 ms). To reproduce the table, unpack `dedicated-role/per-window.tar.gz` into a directory and run `python3 dedicated-role/score.py DIRECTORY`.

## Bilateral receive steering on a fresh dedicated client session

A fresh association on `csta6` ifindex 339 used the same permanent MAC after the original mesh station was removed. The tests used 6595 MHz, 160 MHz, standard MTU 1500 and WPA3/PMF. The AP and client independently verified the original four RX masks were zero. Only those four software RX queue masks on each test VAP changed to `b` (CPUs 0, 1 and 3) for phase B. All masks read back correctly before and after each load and returned to zero before A2.

| Queue mask | Client → AP Gbit/s | Loaded p95 ms | AP → client Gbit/s | Loaded p95 ms |
| --- | ---: | ---: | ---: | ---: |
| A1, original 0 | 1.2425 | 3.513 | 1.7686 | 5.757 |
| B, bilateral b | **2.2324** | **16.614** | **2.4675** | **19.858** |
| A2, restored 0 | 1.2719 | 3.881 | 1.6890 | 5.397 |

B delivered 2,243,547,128 receiver bytes over 8.04 s uplink and 2,486,037,952 bytes over 8.06 s downlink. Both directions exceeded the predeclared 2 Gbit/s throughput criterion and missed the 10 ms loaded p95 criterion. All 81 source-bound probes in each B window received replies. This was one A/B/A on one T2 client/AP pair with eight concurrent TCP streams. Each direction ran separately.

The relay-local queue watchdog restored the original queue state; the role watchdog restored the mesh daemon and its original protected station. On the root, the source-bound service check passed twice in 1.802 and 1.660 ms, original boot and wireless configuration digest matched, and the private addresses, rules and listeners were gone. Use `dedicated-role/score.py` on each unpacked archive in `bilateral-rps` to reproduce the table. The CSV contains all 24 boundary readbacks across both endpoints.

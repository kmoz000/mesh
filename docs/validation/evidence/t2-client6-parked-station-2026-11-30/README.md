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

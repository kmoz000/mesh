# Selecting a parent from measured application performance

In a three-node OpenWrt radio simulation, the opt-in daemon accepted a faster parent in **10/10** trials and rolled back from a slower parent in **10/10**. The same direct-to-root move removed a forwarding hop to the root-hosted service and added a hop to the relay-hosted service. Both candidate links remained associated and reachable. Each run re-formed the topology and evaluated one acknowledged 1 MiB upload and one 1 MiB download per parent.

| Service location | Parent measured | Median upload (Mbit/s) | Median download (Mbit/s) | Median TCP connect time (ms) |
| --- | --- | ---: | ---: | ---: |
| Root | Original | 26.4 | 26.5 | 8.853 |
| Root | Candidate | 1370.3 | 1480.3 | 0.107 |
| Relay | Original | 1255.6 | 1348.1 | 0.120 |
| Relay | Candidate | 26.5 | 26.5 | 8.718 |

The root-service trials received 1,020 of 1,071 probes. Their maximum inter-reply gap was 571.4 ms. The relay-service trials received 1,547 of 1,641 probes. Their maximum inter-reply gap was 410.5 ms.

Every trial checked the controller's terminal outcome, the leaf's BSSID, independent hostapd authorization, post-decision traffic and the two directional measurements. The comparator requires over 10% improvement in the weaker direction and limits regression in either direction and TCP connect time to 10%. The leaf began on a relay, and the alternative was the root. The experiment evaluates a proposed shorter rootward route. Exploration of a degraded direct path toward a longer alternate has a separate gate.

The ARM64 binary SHA-256 was `287be2b47a262b1e00fa54d4865dffa67d2b9e4ff49b4f0832ef5766903992ba`. The fixture used OpenWrt 24.10.4, QEMU, mac80211_hwsim, WPA3-SAE, and the actual source-bound measurement endpoint. Linux netem added 4 ms of delay and a 30 Mbit/s limit to each direction of the relay-to-root link. The unshaped virtual radio omits physical airtime. Its transfer rates characterize the fixture alone.

Early runs timed out waiting for fresh candidate evidence or rolled back with an unavailable measurement. During development the agent qualified 5/5 faster candidates but fully measured just 1/5 slower candidates before it could repopulate a flushed bridge forwarding entry. The final build permits one empty source-bound TCP connection when neighbor or forwarding evidence is missing, then verifies the actual station port before measuring. A known competing bridge port is rejected. The earlier [9/10 parent-switch campaign](openwrt-parent-campaign-2026-11-29.md) remains a separate result. Its unclassified failure did not recur in two additional twelve-run investigations, one of which used diagnostic instrumentation.

After integrating the local intervention journal, a fresh run of each measured scenario also passed. Receipts showed Join and Commit for the faster path and Join and Restore for the slower path. Neither journal claimed coverage of external managers. [Faster-path receipt](evidence/openwrt-measured-parent-2026-11-29/parent-service-gain-journal.json) and [slower-path receipt](evidence/openwrt-measured-parent-2026-11-29/parent-service-loss-journal.json).

Reproduce with `python3 tools/vlab/vlab.py setup`, then run `parent-service-gain` or `parent-service-loss` with the same tool. [Root-service trial log](evidence/openwrt-measured-parent-2026-11-29/root-service.txt) and [relay-service trial log](evidence/openwrt-measured-parent-2026-11-29/relay-service.txt).

## A degraded direct parent versus a two-hop relay

On 30 November, five consecutive fresh three-node starts switched the leaf
from the root AP to a relay AP and restored source-bound service. In each
start the leaf measured the root at −85 dBm. The simulated root-to-leaf WDS
port was limited to 30 Mbit/s with 4 ms added delay. The relay reached the
root through a separate WDS port. The daemon had to measure improvement in
both directions, verify the rootward topology and reconcile against the
remote relay's station readback. Each trial verified the final BSSID and
authorized station independently. Maximum inter-reply gaps were 401.6,
414.2, 352.6, 386.0 and 365.9 ms at a requested 50 ms probe interval.
Four runs additionally preserved and verified the agent mutation journal.
The first recorded both traffic and controller outcome but omitted the journal.

The tested ARM64 binary hash was
`67b463f4253cfdd33e0d84f8445c2a7621e0e828a0c696820c9a24f7fe88a5bb`.
A preceding diagnostic build rejected one directive before taking service
measurements. A separate attempt to automate repetitions lost the guest SSH
transport before another measured trial. The five trials above started
after restarting the isolated guest. Reproduce with
`python3 tools/vlab/vlab.py parent-degraded-relay --json result.json`.
The rates characterize the simulated radio and configured service path.
[Per-start traffic, service measurements and controller outcomes](evidence/openwrt-degraded-parent/trials.json)

# Physical root controller trial

On 2026-11-30, the private trial on the root T2 ran the clean ARM64 CI controller from `ff749594` with the enrolled administrative station mapping, v3, automatic parent selection and remote parent proof enabled. The other T2 kept running its installed legacy agent. The independently tested 90-second local watchdog restored the registered stock controller 5.727 seconds after rollback began. The installed executable and service init matched their original SHA-256 digests.

The candidate acknowledged 42 reports from the enrolled relay. All 42 qualified two-second controller snapshots showed its expected node identity, current AP and advancing sequence. The last qualified sample reported zero authentication failures and 84 decode errors. This capture does not identify the frames that caused those errors. The trial had one known relay and exercised no alternate parent or parent switch.

Across the 170-second probe window, Wi-Fi pings returned 170/170 in each direction. The independent Ethernet management SSH stream returned 170/170 numbered echoes. All 60 root path snapshots showed the same AP process and interface, authorized station, management frame protection and bridge forwarding entry. All 60 relay samples reported a live controller and working backhaul. One-second probes do not rule out interruptions between requests.

The future-init check rendered a private copy of the real configuration with the packaged init. It matched the existing registered command plus the four parent-capable options, exact original environment and expected live enrollment. The physical activation exercised a transient supervised process replacement. A persistent install, reboot and a physical candidate-to-candidate respawn were outside this run.

The compressed JSON lines contain allowlisted observations. The guard events carry root-clock UTC. The Wi-Fi RTT comes from each router's ping command. The Ethernet timestamps include travel through the host management connection. The guard marker and mount checks in `restoration.json` attest cleanup.

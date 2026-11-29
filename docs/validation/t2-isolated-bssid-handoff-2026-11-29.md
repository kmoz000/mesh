# Two-BSSID handoff on an isolated T2 radio

On 29 November 2026, one T2 relay served as an over-the-air station and the other T2 hosted two disposable APs on the same 2417 MHz / 20 MHz radio. Each AP advertised the same private test SSID and required PMF. The APs shared an isolated bridge with a common IPv4 endpoint. The station used the firmware-matched address verified in the [isolated client trial](t2-isolated-24ghz-client-2026-11-29.md). BSSID A was 06:03:7f:12:15:15 and BSSID B was 0a:03:7f:12:15:15. The production backhaul remained on its own 6595 MHz radio.

The relay timed each change from its first control command to the first observed COMPLETED status with the expected BSSID, station MAC, SSID, frequency and key-management suite. Monotonic time includes command processing and status polling. Independently, it issued unicast ARP requests every 50 ms over the test station VIF to the verified private bridge MAC. The largest observed reply-to-reply gap includes sampling and scheduling. Each successful service check also ran a single source-bound, 2 Mbit/s paced TCP stream over the handoff.

| Station command and direction | Security completion | Largest ARP reply gap | ARP replies / sent | TCP receiver bytes |
| --- | ---: | ---: | ---: | ---: |
| Pin BSSID, ROAM, B → A | 4,641.2 ms | 4,662.2 ms | 129 / 219 | 2,752,512 |
| Pin BSSID, ROAM, A → B | 4,662.7 ms | 4,671.1 ms | 128 / 218 | 2,752,512 |
| DISCONNECT, confirm disconnected, pin, RECONNECT, B → A | 955.5 ms | 919.1 ms | 204 / 220 | 2,752,512 |
| DISCONNECT, confirm disconnected, pin, RECONNECT, A → B | 913.4 ms | 950.2 ms | 203 / 220 | 2,752,512 |

All four rows used ordinary SAE. In each row the original TCP connection survived and delivered an average of 2.001 Mbit/s over 11 seconds. That run average includes recovery and does not bound interruption. An initial unpinned A → B attempt missed the five-second acceptance window and returned to A. Cold, pinned association to B subsequently completed. On the pinned ROAM trial, root-side diagnostics showed the first WPA four-way exchange retried before a fresh association authorized the station. Target pinning and full reconnect each ran only once in each direction.

This measures commanded same-channel BSSID changes between the two available routers. Physical cross-node roaming would require a separately positioned client and APs on different mesh nodes. No RF movement, roaming trigger quality, inter-node forwarding latency or population percentile was measured.

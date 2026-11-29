# T2 client throughput under the native 5 GHz scheduler

On 29 November 2026 a relay T2 acted as a WPA3-SAE station on a second T2's isolated AP. Both used 5745 MHz, 80 MHz width, center 5775 MHz and required PMF. The station used 06:03:7f:12:46:46 and the AP used 0e:03:7f:12:41:41. Traffic originated and terminated on the router CPUs. The source-bound /30 used unbridged disposable interfaces. The live 6595 MHz mesh backhaul remained on a separate PHY. This is a router-as-client measurement; the traffic did not traverse an extra wireless mesh hop.

Each direction used four unpaced TCP streams for ten seconds. The command was `iperf3 -c 198.18.88.1 -B 198.18.88.2 -t 10 -P 4 -J`, adding `-R` for AP → station. The server was the existing wildcard TCP/5201 listener. Verified JSON shows TCP with four streams, and the installed iperf3 3.10.1 omitted target_bitrate. No bitrate flag was provided.

| Live wifi1 scheduler rate on both devices | Station → AP receiver | AP → station receiver |
| --- | ---: | ---: |
| Configured 30 Mbit/s, initial | 29.777 Mbit/s | 29.839 Mbit/s |
| Temporary 5000 Mbit/s | 1,354.853 Mbit/s | 1,416.884 Mbit/s |
| Restored 30 Mbit/s | 29.896 Mbit/s | 29.835 Mbit/s |

Both wifi1 radios were configured for native TDMA and reported `1 0 30 64 0 1000` in UCI and the live driver. Only the third field changed during the higher-rate test. The installed QSDK wireless initialization script writes this six-field tuple to the radio's debugfs cfg file. Both temporary writes reported a write error while independent reads showed the requested tuple was active. Each router armed a local restore watchdog before writing. The original scheduler switch, group policy, slot length, guard and slot count remained in force. No persistent configuration was written.

The higher-limit run reported 10 sender retransmissions in the station-to-AP direction and zero in reverse. Both capped runs returned within 0.2 Mbit/s of the original receiver values. See the [extracted source-bound measurement records](evidence/t2-client-5ghz-tdma-2026-11-29.log).

The temporary VIF is specific to this paired T2 measurement. The experiment does not establish that overriding an operator's configured rate is appropriate on other networks. Neither 320 MHz nor a consumer client was tested.

At teardown the relay returned to its original channel 116, 5580 MHz with 80 MHz width and center 5610 MHz. Its original AP interface index, BSSID and wireless configuration hash matched. Both the UCI tuple and live rate returned to 30 Mbit/s. No isolated route, test station, credentials, guard or test binary remained on the relay. The production source-bound backhaul probe received all three replies.

The final read-only check waited for the native DFS CAC state to return to 0. At relay uptime 312897 seconds QSDK reported channel 116 and the original 80 MHz width; hostapd reported ENABLED at 5580 MHz with zero associated clients, and the live scheduler still reported 30 Mbit/s.

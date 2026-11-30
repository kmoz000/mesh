# Stock backhaul TCP capacity after controller activation

The deployed root transferred data to the incumbent relay over the existing 6595 MHz, 160 MHz association. The committed root process and boot were unchanged 7,952 seconds after the installation commit. The test used the existing relay listener on port 5201 and one iperf3 process with eight parallel default-MSS TCP streams, then repeated in reverse. The root bound its source address to the Wi-Fi service path. Root station byte counts increased by 1,560,651,283 TX bytes during the measured forward run and by 1,375,776,552 RX bytes during the reverse run. Both radios retained the 5000 Mbit/s TDMA setting and the four VIF RX queue masks remained zero.

| Data direction | TCP receiver Gbit/s | Loaded ICMP RTT p95 | Replies | Endpoint PHY snapshots |
| --- | ---: | ---: | ---: | --- |
| Root to relay | 1.492 | 4.848 ms | 60/60 | Root TX and relay RX both 4211.2 Mbit/s |
| Relay to root | 1.295 | 4.667 ms | 60/60 | Relay TX and root RX both 6376.0 Mbit/s |

The ping sampler used 60 source-bound echo requests with a one-second deadline and 100 ms spacing. All probes completed before the transfer ended. The p95 uses nearest rank. Both TCP senders reported zero retransmissions in these measured runs. Each PHY rate is an instantaneous driver observation, and each goodput value spans the receiver's entire eight-second test.

An earlier pair delivered 1.463 and 1.364 Gbit/s in the same order. BusyBox rejected fractional ping intervals, so that pair has no measured loaded latency. A setup attempt also encountered unsupported fractional sleep. A subsequent busy-listener refusal had no connected streams. The successful pair used the available microsecond sleep and a fresh idle check, without changing the existing listener or either radio. The physical Ethernet management link read 100 Mbit/s full duplex at both ends; it was not throughput-tested here.

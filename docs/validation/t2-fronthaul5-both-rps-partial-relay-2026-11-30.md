# Real 5 GHz client RPS comparison: guarded partial result

A separate private WPA3-SAE/required-PMF root T2 client joined a disposable relay T2 AP at 5745 MHz/80 MHz with four independent `iperf3` servers at `198.18.88.4:5202–5205` in a private namespace. A1 used four RX queue RPS masks `0` on both client and AP. B changed only those eight owned VAP masks to `d` (CPUs 0, 2, 3), avoiding the previously hot CPU1. Exact boot/netdev/bridge identity, Ethernet management and 6 GHz fallback were guarded. Both wifi1 TDMA radio caps were set to the previously tested 5000 Mbps trial envelope before association.

| Completed phase | Client→relay receiver | Relay→client receiver | Loaded RTT p95 |
| --- | ---: | ---: | ---: |
| A1, masks `0` | 1,349.900 Mbps | 1,379.243 Mbps | 10.344 / 17.051 ms |
| B, masks `d` | **1,662.612 Mbps** | **1,588.883 Mbps** | **30.202 / 21.962 ms** |

Each figure is a conservative six-second common-window result from four two-stream processes. Root reported TCP retransmissions A1 522/63 and B 0/68 for upload/download respectively. The B treatment improved measured throughput but raised p95 RTT, especially client→relay. The separate relay [1 Hz CPU, softnet and QSDK peer trace](evidence/t2-fronthaul5-rps-cutoff-relay-2026-11-30/rps-monitor.txt) recorded an EHT80 client with RXNSS/TXNSS 4/4, last PHY rates 2402 Mbps, and roughly −32 dBm RSSI.

**The A2 return phase was not run.** The relay's independent TDMA watchdog restored the radio cap to stock 30 Mbps before that phase could begin. Both A1 and B finished before the cutoff, but without A2 this is a partial comparison, not an A/B/A attribution or a 2 Gbit/s client result. Relay radio cap read back 5000 during B; a peer-specific quota readback was not retained for this exact run. The earlier fresh-admission trial established that pre-association cap changes can latch into the peer, but it must not be substituted for this run's missing receipt. No further tuning permutations were attempted.

The four owned AP RPS masks were restored to `0` before the AP was removed; the root also restored its station masks. The private AP, bridge, namespace, servers, keys and exact INPUT state were removed. Relay stock `ath1` returned to 5580 MHz/80 MHz, TDMA to `1 0 30 64 0 1000`, original boot unchanged, and source-bound 6 GHz fallback ping passed 1/1 at 1.984 ms. [Relay guard and restoration receipts](evidence/t2-fronthaul5-rps-cutoff-relay-2026-11-30/) are retained.

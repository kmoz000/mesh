# Protected BTM with managed-client recovery

A managed T2 station successfully moved in both directions between two BSSIDs on a second T2. Each destination authorized the station with SAE and required PMF, then carried source-bound TCP traffic. The observed gap between the last source-port SYN-ACK and the first target-port SYN-ACK was 1.411 s from A to B and 1.228 s from B to A.

| Direction | Root invitation to target authorization | Source disconnect to target authorization | Root observed TCP response gap |
|---|---:|---:|---:|
| A → B | 650 ms | 570 ms | 1.411 s |
| B → A | 510 ms | 380 ms | 1.228 s |

Both APs ran on the same root radio at 2417 MHz/20 MHz, on one isolated bridge. A was 06:03:7f:12:15:15 and B was 0a:03:7f:12:15:15. Each had a same-SSID Neighbor Report for its peer, including candidate preference 255. The source AP accepted one cameshd BTM invitation in each direction with the source client authenticated, authorized and MFP enabled. The client accepted the invitation, matched the named candidate, temporarily pinned that BSSID for a clean reconnect and then restored its unpinned configuration. This client recovery action distinguishes this result from the earlier timeout observed with ordinary supplicant roaming.

The station issued short TCP connections from 198.18.88.2 to the root's 198.18.88.1:5201 every 100 ms. Independent Ethernet-header observers on both APs matched each incoming SYN to a returning SYN-ACK on its ephemeral source port. The first 554 matched pairs were split across A, B and A again. The reported TCP gaps use the two reply timestamps that bracket each change of AP. Root authorization timings use root monotonic timestamps sampled at 10 ms resolution. Two successful managed-station moves establish a same-radio bench result; cross-node behavior, arbitrary consumer clients and 802.11r latency require separate measurements.

Root cleanup removed the test APs, bridge, temporary credential and executable stage. Its stock radio remained at 2417 MHz/20 MHz, the fallback probe passed, and management over Ethernet, original boot ID and wireless configuration checksum were verified.

[Neighbor rows, invitation receipts, authorization timestamps, TCP counters and rollback](evidence/t2-managed-btm-root/events.txt) · [Matched SYN and SYN-ACK timestamps by AP and client port](evidence/t2-managed-btm-root/tcp-source-ports.txt)

## Integrated Go command

A later run replaced the station recovery prototype with `cameshd managed-roam` (station binary SHA-256 `2dcf5d6d98b751e100bd86ace3227c29a2e76c621460430fcedb079b73ff7226`). It moved the client from B to A. The root recorded invocation at monotonic 311533.28, source disconnect at 311533.35 and target authorization at 311533.72. Target A carried client TCP traffic. The last source SYN-ACK and first target SYN-ACK were 1.115500 s apart. The station reported authorization on the requested BSSID and restored its unpinned network policy.

[Integrated binary B-to-A root receipt and service timings](evidence/t2-managed-btm-root/go-first.txt)

## Final integrated ARM64 build

The identical station binary, SHA-256 `6f76bb0592337ed2eb6951835fd59c95f2e2e0e7f2a5aeeee235cc6131931351`, completed a fresh reciprocal campaign. Each run of `cameshd managed-roam` armed its own private supplicant monitor. It completed on the requested target and reported a return to unpinned network policy. Both APs supplied independent MFP authorization and client TCP evidence.

| Direction | Request to target authorization | Source disconnect to target authorization | Gap between APs' matched TCP responses |
|---|---:|---:|---:|
| A → B | 500 ms | 430 ms | 1.370194 s |
| B → A | 550 ms | 470 ms | 1.510018 s |

The station left A again 9.34 seconds after its second requested handoff succeeded. Root A received a driver station-deletion event, the client reported disconnect reason 3, and B authorized the station 580 ms after A disconnected. No further BTM invitation was sent, and both APs remained active. The last A and first B TCP replies in this additional unrequested move were 1.750464 s apart. The logs do not establish which component triggered the disconnect. Target retention beyond the immediate service check remains unverified.

The APs shared a single radio and channel. These are two requested events and one subsequent autonomous move with one managed T2 client. The response-gap calculation uses the last matched SYN-ACK on the old AP and the first on the new AP. The active TCP probe interval was 100 ms.

[Final binary root authorization, matched response gaps and restoration](evidence/t2-managed-btm-root/go-final.txt) · [Per-AP SYN and SYN-ACK timestamps and client ports](evidence/t2-managed-btm-root/go-final-ports.txt)

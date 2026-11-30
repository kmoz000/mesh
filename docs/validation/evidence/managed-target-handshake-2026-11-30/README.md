# Managed WPA3 handoff while the target handshake is in progress

A managed station in the release candidate could reject its selected AP during the final ownership check if the BSSID changed to the authorized target while the target handshake was still in progress. The fix at [71d5a136](https://github.com/kmoz000/mesh/commit/71d5a136) observes that target for the remainder of one shared 900 ms interval. A verified completion skips disconnect and pinning. A stalled handshake can enter guarded recovery after the interval when the selected network and station identity still match.

The Linux regression replays a target in the four-way handshake, a stalled target and an unexpected target state. Run `go test ./cmd/wmeshd -run '^TestManaged'` on Linux. The replay verifies the race-specific decisions independently of whether the radio simulator reproduces that timing.

On three OpenWrt hwsim radios, two AP namespaces shared a bridged service and a third namespace ran the managed station. Each row used a fresh WPA3 profile with required PMF, a controller-issued 802.11v invitation, and 180 client-to-service probes bound to the station at 50 ms intervals. The control-plane and target-AP events are in [handoffs.txt](handoffs.txt).

| Security suite | Station and target AP after handoff | Concurrent probe replies | Follow-up replies |
|---|---|---|---|
| [SAE](SAE.json.gz) | Completed, authorized, PMF | 174/180 | 3/3 |
| [FT-SAE](FT-SAE.json.gz) | Completed, authorized, PMF | 174/180 | 3/3 |

Both transitions completed natively. These two simulation runs demonstrate forwarding on the target. The regression supplies the evidence for the stalled-handshake branch. Physical roaming between distinct APs remains a separate qualification.

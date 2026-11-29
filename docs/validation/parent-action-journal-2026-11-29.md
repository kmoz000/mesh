# Parent intervention evidence from the running daemon

The relay can now record the start and return of each parent-trial Join, Commit and Restore operation. Two OpenWrt virtual-radio runs exercised the production daemon, WPA3-SAE association, the kernel forwarding path and the rollback timer. A separate controller receipt confirmed the same trial ID and final BSSID in each run.

| Virtual-radio case | Recorded actions | Final authorized parent | Bound ICMP received / sent | Largest reply gap |
| --- | --- | --- | ---: | ---: |
| New parent forwarded traffic | Join returned in 410 ms. Commit returned in the same 10 ms clock tick. | Root, `42:00:00:00:00:00` | 207 / 212 | 355.4 ms |
| New parent dropped traffic | Join returned in 370 ms. Restore returned in 430 ms. | Previous relay, `42:00:00:00:03:00` | 200 / 245 | 2,848.6 ms |

The fault fixture counted 38 dropped packets on the target path in the second run. Operation intervals measure time inside each call. Reply gaps measure the separate continuous traffic stream. These runs used mac80211_hwsim and provide software-path evidence. [Applied receipt](evidence/parent-action-journal/parent-switch.json) · [Rollback receipt](evidence/parent-action-journal/parent-rollback.json)

Set `WMESH_PARENT_ACTION_JOURNAL=1` on the agent to publish JSON journal snapshots to stderr. Enabling `WMESH_PREDICT_V2_EVIDENCE=1` also starts this journal and adds its process epoch to deterministic evidence. Each snapshot identifies the boot, process epoch, observation interval, retained call sequences, interface, target BSSID, frequency-independent radio ID and in-flight count. Begin events are recorded before invoking the mutator, including attempts that later return an error. The agent records before returning control to the transaction. A separate goroutine publishes changes and a 15-second heartbeat, so the controller does not wait for a diagnostic write.

The journal holds 64 events in memory. When it drops a record, it advances its oldest covered uptime and publishes the last discarded sequence. A failed or regressing uptime read breaks coverage. A process restart starts a new epoch. An exit can leave a final in-flight call without a return record. Coverage extends only to a received snapshot's end time.

The scope covers the current agent's three parent-trial operations. The detached recovery process, vendor firmware, another daemon, a direct CLI action and other control paths can change a link independently. Each snapshot records `complete=false` and `external_owners=unobserved`, even in quiet periods. The shadow adapter refuses these partial records and legacy records with unspecified ownership. Its full-journal contract requires explicit coverage for external owners along with its existing identity, continuity, traffic and deterministic checks. These measurements produced no field labels or weight updates.

The virtual-lab commands below verify journal continuity, the exact action pairs and the independently observed association before writing each result.

```sh
python3 tools/vlab/vlab.py parent-switch --json /tmp/parent-applied.json
python3 tools/vlab/vlab.py parent-rollback --json /tmp/parent-restored.json
```

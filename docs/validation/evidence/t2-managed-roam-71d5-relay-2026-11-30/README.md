# Protected BTM handoffs on clean 71d5a136 candidate: relay receipt

On 2026-11-30 the relay T2 (`.39`) ran a temporary Linux ARM64 `cameshd` binary with SHA-256 `fce488fa86f73079b2b15319e2782e4327dfec8f371adb9517b8869617069e7c`, `vcs.revision=71d5a136207505831c27d8036f8018211d9a2029`, and `vcs.modified=false`. The installed daemon was untouched. Root `.38` supplied two private 2417 MHz WPA3-SAE/PMF2 AP BSSIDs on an isolated `.88.1/30` bridge. The relay used a disposable, unpinned SAE/PMF2 station `csta24` at `.88.2/30`; its separate 6 GHz production backhaul and Ethernet management remained available. Root companion receipt: `docs/validation/evidence/t2-managed-roam-71d5a136-2026-11-30/README.md` (commit `bada883`).

Source B `0a:03:7f:12:15:15` to target A `06:03:7f:12:15:15`, then A to B, each received exactly one protected BTM invitation. The temporary candidate was armed before each invitation. Both commands returned `authorized target with unpinned network policy`. The private supplicant DEBUG trace was reduced to timestamped allowlisted events in `events.txt` and `wnm.txt`; no raw trace or credentials are retained in this receipt.

| Move | BTM request | Target `TRY_ASSOC` | Candidate `DISCONNECT` | Target M1 | Target connected | TCP gap, relay | TCP gap, root |
| --- | --- | --- | --- | --- | --- | --- | --- |
| B→A | 1796035250.711692 | 1796035250.713109 | 1796035250.759431 | 1796035251.110179 | 1796035251.122865 | 1.200495 s | 1.232618 s |
| A→B | 1796035281.997105 | 1796035281.998598 | 1796035282.044175 | 1796035282.384074 | 1796035282.394890 | 1.300408 s | 1.307715 s |

The target association attempt started 46.3 and 45.6 ms before the candidate's explicit control-interface `DISCONNECT`. Target EAPOL M1 and completion occurred only after that command in both moves. The new candidate therefore did not preserve these already-started native handshakes. Source `STATUS` was saved before each invitation and showed the expected source BSSID `COMPLETED`; no `STATUS` readback was taken in the narrow interval from target `TRY_ASSOC` to `DISCONNECT`, so its intermediate BSSID field is unknown. This receipt does not claim a native-success path.

`traffic.csv` contains 1,187 scheduled source-bound TCP connect attempts at 100 ms cadence with an 80 ms deadline from `.88.2` to `.88.1:5201`: 1,164 succeeded. The only failure runs were seq 206–216 (11 misses) and 519–530 (12 misses). Gap is last successful attempt start to first resumed successful attempt start. Root's independent matched TCP packet gaps are shown for comparison. The target was ultimately SAE authorized with PMF after both moves. The packet response gap is a service measurement, not an RF or roaming firmware timer.

The test used private credentials stored on device with mode 0600 and a 280 s station watchdog. An independent Ethernet-origin 300 s CSA guard restored stock 2462 MHz after the client was removed. The root AP owner separately stopped its private APs and verified stock state. See `cleanup.txt` for the relay final identity and path readback.

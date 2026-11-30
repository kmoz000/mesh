# Two protected T2 handoffs with candidate 71d5a136

The T2 station started a target-specific association in both directions. Its supplicant then received an explicit DISCONNECT about 46 ms later in each case. The first observed target EAPOL message 1 came after that command. Both targets subsequently authorized the station with management frame protection and carried source-bound TCP connections.

| Requested move | Target association attempt before DISCONNECT | Root request to observed target authorization | Last source reply to first target reply | Matched target replies before next invitation or end |
| --- | ---: | ---: | ---: | ---: |
| B → A | 46.322 ms | 0.54 s | 1.232618 s | 311 |
| A → B | 45.577 ms | 0.42 s | 1.307715 s | 667 |

The relay ran clean ARM64 commit `71d5a136207505831c27d8036f8018211d9a2029`, SHA256 `fce488fa86f73079b2b15319e2782e4327dfec8f371adb9517b8869617069e7c`. Root issued one AP-initiated BTM invitation in each direction using its existing controller identified in `preflight`. Both APs used SAE and required PMF on the same physical 2.4 GHz radio, at 2417 MHz and 20 MHz channel width. Each request specified one eligible target with no disassociation timer. Final root readback showed B authorized after 33 s on target.

The station supplicant logged target A association at UTC 1796035250.713109 and DISCONNECT at 1796035250.759431. For B the respective times were 1796035281.998598 and 1796035282.044175. Target A received its first EAPOL message 1 at 1796035251.110179, 350.748 ms after DISCONNECT. For target B it arrived at 1796035282.384074, 339.899 ms after DISCONNECT. Both candidate invocations reported `authorized target with unpinned network policy`, the guarded recovery path. The station trace had no STATUS snapshot between the association attempt and the command. The association attempt identifies the selected target before recovery. It does not establish completion of SAE authentication, receipt of an EAPOL message at that point, or which BSSID the synchronous STATUS command exposed to the candidate.

## Replay

Run `python3 analyze.py` in this directory. It reads the packet-header excerpts from each private AP, matches source and destination IP/port and Ethernet identities, and requires the SYN-ACK acknowledgement to match the SYN sequence. The probe opened a new TCP connection every 100 ms with an 80 ms deadline. The reply gap includes probe scheduling and connection recovery. AP request and authorization times come from the same root uptime clock. `offset` aligns it to packet UTC timestamps.

The root controller withdrew both private APs, their bridge and the private address. Root retained its original boot, wireless configuration digest, channel, Ethernet carrier and independent management reachability. The per-interface header traces contain only SYN/SYN-ACK metadata for this test. `final-live` predates fixture teardown.

# Guarded T2 EHT320 trial — 28 November 2026 UTC

The two live T2 routers were tested with a temporary 320 MHz 6 GHz root AP
profile on channel 129, center 6745 MHz. The trial used the opt-in renderer
from an **unreleased staged `/tmp` binary**; the installed v0.1.0 daemon ELF
was not replaced on either router. Root `wifi2.htmode` was changed only in
UCI's pending state, and the trial supervisor carried a timed EHT160 restore.
Root and relay management remained reachable through their independent `eth0`
routes. The shared root `wifi2` radio also carries vendor APs `ath2` and
`ath21`, so the reload was not isolated to wmeshd.

The root `wmbh0` and relay `wmbhsta0` interfaces both reported **320 MHz**,
channel 129 and center1 6745 MHz. The relay associated and passed a brief
source-bound ping. Eight parallel TCP streams then ran for eight seconds in
each direction over `10.98.98.2 ↔ 10.98.98.1`:

| Width | Direction | Receiver average | Best full second | TCP retransmits |
| --- | --- | ---: | ---: | ---: |
| 160 MHz baseline | Relay → root | 1406 Mbit/s | 1568 Mbit/s | 0 |
| **320 MHz trial** | Relay → root | **1326 Mbit/s** | 1517 Mbit/s | 0 |
| 160 MHz baseline | Root → relay | 1613 Mbit/s | 1764 Mbit/s | 0 |
| **320 MHz trial** | Root → relay | **1653 Mbit/s** | 1799 Mbit/s | 0 |

The 320 MHz averages were lower by 80 Mbit/s in one direction and higher by
40 Mbit/s in the other. These are single short runs, so the differences are
not a reliable performance gain. The 2–3 Gbit/s target was **not reached**.
The relay later reported `wpa_state=DISCONNECTED` while the root AP still
reported 320 MHz. This shows the 320 MHz configuration was **not stable during
the trial**; the exact reason for disconnection is not established.

The guard was terminated early and restored the known 160 MHz profile. The
root wireless file SHA-256 matched its pretrial value
`53593a5d33a830071814cf89d15f11295a070859ed1a4b5f39738a77554289bf`,
with zero pending UCI changes. Both installed daemon ELFs still matched the
tagged v0.1.0 SHA-256
`553ce611a69bcaf72472cdfa7ef6cbe6064d946a5a8c1417e05d0be7b0912a95`.
Both interfaces returned to 160 MHz; the root reported one active node, the
relay reported `selected_path=single`, and vendor AP interfaces `ath2` and
`ath21` were present. The two temporary TCP firewall rules were absent.

A 20-second source-bound relay-to-root check after rollback received
**200/200** replies at 100 ms intervals. Its median RTT was 1.77 ms, p95
3.24 ms and p99 4.22 ms; this older staged probe did not report scheduler
validity fields, so it is a continuity observation rather than a release
timing gate. The [trial log and post-rollback raw trace](evidence/eht320-guarded-trial/)
are retained with SHA-256 hashes.

QSDK TDMA remained at the existing `1 0 5000 10 0 10` setting; this was not a
TDMA A/B experiment. The self-managed 6 GHz regulatory readback carries
`NO-OUTDOOR`; installation eligibility was not independently verified.
This trial does not qualify 320 MHz for production, client throughput,
roaming, multi-hop latency, or self-healing. The supported profile remains
the measured 160 MHz single-link T2 release.

# Ten client-bearing Ethernet fault cycles on the T2 pair

The root scripted ten two-second upstream VLAN port detaches followed by three seconds with the port restored. The physical Ethernet carrier and the VLAN carrier stayed up at every phase boundary. The relay's production Manager ran with a distinct client in a Linux network namespace. The client repeatedly opened TCP connections to the root at 198.18.90.1:5201. Its source was 198.18.90.3. The root captured headers at both trial bridge ports. The radio alternative used Ethernet over GRE across the live 6595 MHz Wi-Fi mesh link.

| Root packet result | Ten strict detach intervals | Ten following restore intervals |
| --- | ---: | ---: |
| Cycles with a matching SYN and SYN-ACK on the expected port | 10/10 on radio tunnel | 10/10 on Ethernet VLAN |
| Matching pairs on the expected port | 50 | 95 |
| Matching pairs on the Ethernet VLAN while detached | 0 | — |

Each detach yielded three to seven matched TCP handshake pairs on the tunnel. Actual captures on the radio netdev decoded both directions of a client TCP connection inside GRE. During failback some connections still used the tunnel after the root restored the Ethernet bridge port and before the relay selected the wired path again. These counts correspond to short phase windows and do not count all client attempts. [Phase counts](evidence/t2-wired-root-campaign-2026-11-29/phases.tsv) and [outer radio packet headers](evidence/t2-wired-root-campaign-2026-11-29/radio.txt).

The relay independently selected the radio tunnel and restored Ethernet ten times each. Of 600 fresh TCP attempts at 120 ms intervals, 470 connected and 130 failed. The largest observed time from the first failed attempt in a run to the next success was 1.680 seconds. The campaign measured recovery of new TCP connections, with a namespace client and GRETAP over a three-address mesh association. It did not exercise an external physical client, native Wi-Fi four-address forwarding or preservation of a single established TCP session.

The root counted a pair only when both directions used the same client port on the same captured interface inside the phase. It compared packet timestamps to root uptime using two clock-offset calibrations and excluded an additional 20 ms at either boundary. Each calibration bracketed reads of /proc/uptime with gettimeofday calls, allowing for its 10 ms resolution. To regenerate the table, run `python3 tools/analysis/t2-wired-root-campaign.py docs/validation/evidence/t2-wired-root-campaign-2026-11-29`. [Recorded phase boundaries](evidence/t2-wired-root-campaign-2026-11-29/campaign.log) and [compressed TCP metadata](evidence/t2-wired-root-campaign-2026-11-29/client-syn.tsv.gz).

After the campaign the root verified that both temporary ports, the bridge, test addresses and routes, and peer-specific GRE input rule were gone. The original boot, wireless/network configuration hashes and base interface memberships were intact. Both the Ethernet peer route and source-bound mesh probe succeeded. [Restoration readback](evidence/t2-wired-root-campaign-2026-11-29/restore.txt).

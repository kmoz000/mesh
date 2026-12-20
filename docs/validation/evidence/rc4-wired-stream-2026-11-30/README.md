# Existing RC4 TCP socket across wired service loss and return

One TCP session established before the fault delivered all 280 numbered 128-byte records in each direction. Each endpoint checked stream order and CRC, retained its original four-tuple and socket inode, and received its peer's FIN. The client issued one dial. The server accepted once and closed the listener. The two interface captures contain one SYN and one SYN-ACK across the entire run. This was an isolated ARM64 OpenWrt guest using the published RC4 executable and the normal agent service-route worker. [Sequence, socket and packet results](result.json) · [Guest command output and release digest](guest.txt)

| Observation | Client → server | Server → client |
| --- | ---: | ---: |
| Application records received and verified | 280/280 | 280/280 |
| Longest interval between received records | 3.439 s | 3.439 s |
| Fault to arrival of the first resumed record | 3.385–3.392 s | 3.385–3.392 s |
| Linux TCP_INFO retransmissions at sender | 5 | 5 |
| Largest delivery gap from fault removal to two seconds after verified return | 107 ms | 107 ms |

Both programs sent every 100 ms independently; the largest send interval was 110 ms. Delivery paused after record 12, then resumed at 13. While the wired drop was still active and the agent had verified Wi-Fi, the AP interface carried 49 payload segments in each direction. After verified return, the wired port carried 159 payload segments in each direction. The agent verified Wi-Fi service 1.777–1.785 s after fault insertion and wired service 2.802–2.889 s after fault removal. Root, agent, probes and interfaces used the same guest clock. The timing bounds enclose the two directional rule changes. Application gaps measure intervals between reads; TCP retransmission counts came from the original endpoint sockets. [Timing markers](marks.gz) · [Agent log](agent.log.gz) · [Recompute results](analyze.py)

The fixture dropped TCP in both directions on the wired VLAN, affecting the health listener and the independent data stream. A fresh gateway ARP and ICMP exchange succeeded during the fault. A separate management route and its probes stayed healthy. The two private virtio Ethernet devices and the simulated SAE/PMF station reached one service endpoint without address translation. Cleanup removed the namespaces and returned both spare NICs to their original state.

Build the Linux ARM64 helper from `./tools/service-stream` and supply its absolute path as the fourth argument to [the guest fixture](../../../../tools/vlab/wired-service-agent.sh). To replay, run `python3 analyze.py` in this directory. The standalone helper can also run at opposite ends of a private hardware service path when its TCP four-tuple is preserved across both media.

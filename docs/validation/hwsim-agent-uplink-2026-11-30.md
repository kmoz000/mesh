# Relay daemon wired failover on OpenWrt virtual radios

The Linux ARM64 relay agent adopted an existing protected four-address station and forwarded a downstream client's own MAC address over Wi-Fi during two wired faults. One fault dropped Ethernet carrier. The other discarded all packets at the upstream Ethernet ingress with carrier still up. The upstream bridge relearned the client on the Wi-Fi AP's WDS port during each fault and on its Ethernet port after each recovery. Wired and wireless uplinks were never both members in the phase readbacks. Graceful agent shutdown left the adopted station associated and the wired uplink selected.

Two runs used the same fixture on OpenWrt 24.10.4, kernel 6.6.110 with mac80211_hwsim. Each ran a real WPA3-SAE hostapd AP and supplicant, three isolated network namespaces, and the production `cameshd agent` entry point. The station's kernel four-address flag and the AP's protected, authorized WDS station record were checked before startup. This covers adoption of a provisioned station on simulated radios. Physical QSDK behavior, cold provisioning and application throughput require separate measurements.

| Measured in one run per build | Released alpha.7 | Scoped candidate c9425e0 |
|---|---:|---:|
| Carrier loss → Wi-Fi port selected | 0.51 s | 0.50 s |
| Restored carrier → wired port selected | 2.11 s | 2.06 s |
| Carrier-up ingress drop → Wi-Fi port selected | 1.48 s | 1.45 s |
| Restored ingress → wired port selected | 2.13 s | 2.10 s |
| Continuous client probes received/sent | 205/237 | 204/236 |
| Longest reply gap | 1.502 s | 1.511 s |
| Mesh frames on the bridged client segment | 39 | 15 |
| Mesh frames on the unbridged segment | 15 | 0 |

The timed intervals run from fault command completion until exclusive bridge membership was observed, sampled about every 50 ms. The agent status had to select the same port in every live phase. Each phase had to deliver all three additional independent downstream client probes and show the client MAC on the expected upstream port. The continuous source-bound ICMP stream requested a 50 ms interval and included both fault and recovery windows. The longest gap is elapsed time between consecutive replies.

An independent monitor radio captured a beacon from the spare AP's exact BSSID before and during each run. The release's default AP management replaced the fixture vendor IE with the mesh IE. The candidate, launched with `-control-interface br-mesh -manage-aps=false`, preserved the fixture IE with no mesh IE observed. Independent packet captures counted mesh EtherType 0x88b5 on a bridged client segment and an unrelated unbridged veth. Both outside captures included a successful ICMP request and reply.

## Incoming controller and IEEE 1905 traffic

A separate run of the scoped candidate sent one authenticated mesh Query and one complete IEEE 1905 Topology Discovery to each path. The peer used the real controller implementation to prepare a fresh Query for the relay's current authenticated Announce. The discovery message advertised the sending veth's own AL and interface MAC. Independent packet captures in the relay namespace confirmed both frames reached each recipient interface.

| Recipient | Agent RX frames | Queries received | Advertised AL MAC recorded |
|---|---:|---:|---|
| Unbridged interface | 0 | 0 | No |
| Selected bridge | 1 | 1 | Yes, as an approximate neighbor |

The peer authenticated the relay's live challenge response on the selected bridge. Agent status recorded zero authentication failures and zero decoding errors in both phases. The mesh RX counter and the observed IEEE 1905 neighbor are separate readbacks. [Ingress run](evidence/hwsim-agent-uplink-2026-11-30/ingress.txt)

## Reproduction

Run on the disposable virtual lab with an extracted Linux ARM64 binary for each variant. The unscoped invocation checks the release's defaults. The scoped invocation checks the candidate's isolation.

```sh
python3 tools/vlab/vlab.py setup
python3 tools/vlab/vlab.py agent-wired --bin /path/to/alpha7/cameshd
python3 tools/vlab/vlab.py agent-wired-bounded --bin /path/to/candidate/cameshd
python3 tools/vlab/vlab.py agent-control-ingress --bin /path/to/candidate/cameshd
```

The receipts include binary SHA-256, station authorization, phase measurements, kernel forwarding database readbacks, probe summaries and the result of each isolation check. [Released alpha.7](evidence/hwsim-agent-uplink-2026-11-30/alpha7.txt) · [Scoped candidate c9425e0](evidence/hwsim-agent-uplink-2026-11-30/candidate.txt)

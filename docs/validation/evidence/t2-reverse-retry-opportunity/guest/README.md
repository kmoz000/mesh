# Two-gateway return ownership in a disposable OpenWrt guest

The same normal cameshd agent at 72d67905 ran in all eight slots. Its two paths were a spare virtio Ethernet VLAN and an authenticated mac80211_hwsim station. QMP lowered the dedicated client NIC for 2 seconds on each slot. The service namespace had independent wired and wireless return interfaces. An application made one full-duplex TCP connection from the dedicated service address per slot. Each end generated 220 numbered records at 100 ms intervals. A separate TCP port served health checks.

A used the original connection's last incoming interface to choose its reply path. B additionally installed a private service-side rule after observing the relay agent's post-move Wi-Fi TCP verification. The rule matched the exact server and client addresses and application server port and selected the already-owned Wi-Fi table. The fixture removed the override after verified Ethernet return. Only the disposable, single-client namespace authorized this state change. Reading a local test process's log in the guest substituted for any authenticated inter-device protocol. All slots preserved the original socket identities, 220 ordered records in each direction, management default, empty temporary marked-return state and cleanup. All reported per-interface capture drops were zero.

| Timing from first observed carrier zero to first newly generated reverse record delivered | A1 | B1 | B2 | A2 |
|---|---:|---:|---:|---:|
| Ordinary guest, ms | 146.589 | 175.985 | 133.529 | 144.907 |
| Temporary asymmetric ingress loss, ms | 3386.070 | 269.833 | 221.023 | 1596.946 |
| Reverse records delivered during strict carrier zero, asymmetric case | 0 | 20 | 20 | 20 |
| Reverse records delivered before asymmetric ingress reopened | 0 | 3 | 2 | 0 |

In the asymmetric case, identical guest rules temporarily suppressed Wi-Fi packets of the original TCP connection at service ingress, allowing independent health connections and reverse application packets. A background worker flushed the rule after an 800 ms sleep. Exact per-slot gate readbacks, post-zero times, application sequence and capture stats are in the raw archive. No field packet loss mechanism or incident probability was inferred from the imposed rule. The ordinary guest already tracked the original connection quickly. Both B slots advanced initial reverse delivery when the old connection reached the peer late. The second A control still delivered bidirectional payload within strict zero. These eight short slots do not establish an unconditional success rate.

## Reproduction

Patch a disposable copy of `tools/vlab/wired-service-agent.sh` at 4e06814c with `separate-gateways.patch` for the natural guest run. Applying `asymmetric-ingress.patch` on top creates the asymmetric variant. Stage them as `/tmp/return-proof/guest.sh` and `guest-edge.sh` in the guest. Stage `tools/service-stream` and the Linux arm64 normal CLI in the same directory as `stream` and `agent`. Observed SHA256 digests were b9a7473796414c9de71727ee4156c800a11c43032c5ce0acceae1bcad73fec56 and e34594c331ec65d6527bdb16d7f0c747ecefffe08c4a1042a3749357a5a42eb8 respectively. The guest requires two unused virtio Ethernet NICs, two unused hwsim PHYs, nft, iproute2, hostapd, wpa_supplicant, tcpdump and uhttpd. The host directory provides an authenticated guest-only SSH wrapper named `ssh` and the QMP socket `qmp3` with spare NIC `trialwire`. Invoke `python3 run.py DIR natural` and `python3 run.py DIR asymmetric`. Each uses fresh ABBA files and leaves the spare QMP link up in a finally block.

To replay existing evidence, extract `raw.tar.gz` into a new directory and run `python3 ../guest_score.py DIR`. Two preliminary attempts ended before application or fault because the private gateway had not answered ARP with its service gateway address on loopback. Both cleaned their namespaces; the scored fixture used the explicit per-interface service gateway and pinned lab neighbors.

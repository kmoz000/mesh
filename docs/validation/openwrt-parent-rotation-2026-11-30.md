# Dynamic parent readiness with a stronger unowned BSSID

The OpenWrt hwsim three-node fixture was extended with a fourth AP on the root container's spare radio. It advertised the same SSID and SAE/PMF security as the real root and relay APs, but was deliberately absent from the controller's parent ownership bindings. The leaf's scan showed this unowned BSSID at −14 dBm and the verified direct-root BSSID at −50 dBm before the decision. The unowned AP remained enabled and appeared in the scan after the trial.

With the daemon from `d156467`, the leaf moved from the relay (`42:00:00:00:03:00`) to the weaker, verified direct root (`42:00:00:00:00:00`). Controller trial 1 reconciled as committed. The leaf action journal has exactly one `join` call and one `commit` call, each with matching begin/return records, both for the verified root. There is no action for the unowned BSSID. The final station was independently authorized on the root AP.

The root-hosted service measurement improved from 26.45/26.31 Mbit/s upload/download via the shaped relay path to 1,275/1,424 Mbit/s on the direct path. A source-bound continuous ICMP probe sent 921 packets and received 771, with a maximum reply gap of 391.6 ms. These are hwsim software-path measurements, not physical radio performance or a zero-loss roaming claim.

The prior three-node parent-service-gain trial, without the extra unowned AP, also chose the direct root and measured 26.02/26.49 Mbit/s via relay versus 1,312/1,359 Mbit/s directly. The added AP did not prevent the verified-path decision. The production chooser unit test additionally checks the exact BSSID cycling behavior; the hwsim trace proves the end-to-end switch under stronger unowned competition, while normal logs do not expose each readiness advertisement separately.

Evidence: [structured receipt](evidence/openwrt-parent-rotation-2026-11-30/receipt.json) and [compressed raw scans, logs, ping and AP state](evidence/openwrt-parent-rotation-2026-11-30/raw.json.gz). The raw archive SHA-256 is `143129ce5d892f307ba0bc4ac939248ef6ff4478a3384b06c1b32ada90ce7cc8`.

Reproduce from the worktree with `python3 tools/vlab/vlab.py parent-service-rotation --json receipt.json`. This test requires the opt-in auto-parent fixture and does not enable auto-parent for an unconfigured deployment.

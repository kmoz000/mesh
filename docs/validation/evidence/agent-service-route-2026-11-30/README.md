# Service-route recovery in the running agent

A Linux ARM64 OpenWrt guest ran three consecutive instances of the regular `cameshd agent` command. The service endpoint was a TCP listener on the AP bridge. Two associated, externally provisioned paths reached it, a two-member MLD and a separate WPA3-SAE station on a disjoint simulated PHY. An ingress filter dropped TCP connection attempts and dedicated-source ICMP requests arriving over the MLD while leaving both associations up.

| Event | Time to service verification and kernel route readback |
|---|---:|
| Loss during normal operation → single-link standby | 2.44 s |
| Primary restored after restarting the daemon on standby → MLD | 1.45 s |
| Primary already failed when the daemon started → standby | 2.16 s |
| Primary restored during the fallback hold → MLD | 4.53 s |

The restart retained the working standby throughout 5.13 seconds of observations before the fault was cleared. Source-bound TCP checks verified the selected service before and after promotion. The gateway neighbor entry followed the dedicated address from the primary station MAC to the standby MAC and back. The independent 50 ms ICMP stream returned 1,013 of 1,100 probes. It lost 45 during the first outage and 42 during the second. All 987 probes sent between verified handoffs and subsequent faults or the end of observation returned, including the two failbacks. Times use the same guest monotonic clock and include the fixture’s 100 ms polling interval.

This simulates lost forwarding on the MLD as a whole. It exercises dedicated routed service recovery and daemon restart. It does not measure the physical T2 driver’s ability to keep an MLD forwarding on a surviving member, bridged client roaming, or recovery without a pre-associated standby.

## Reproduce

Use a disposable ARM64 OpenWrt guest with mac80211_hwsim, MLO-capable hostapd and wpa_supplicant, ip-full, nftables, and uhttpd. Use the established [guest setup](../../../../tools/vlab/). The script resets the hwsim module and uses namespaces named wm-mlo-ap and wm-mlo-sta. From a checkout of the recorded source, build the two Linux binaries:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags='-s -w' -o /tmp/ca-route-agent ./cmd/wmeshd
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -o /tmp/t2-probe ./tools/t2-probe
```

Copy the agent to `/tmp/ca-route-agent`, the recorder to `/root/t2-probe`, and both `tools/vlab/mlo-survivor.sh` and `tools/vlab/mlo-service-fallback.sh` to `/root/` on the guest. Copy [guest.sh](guest.sh) to the guest and run it with `sh` as root. The guest generates a per-run key and removes it with its two namespaces on exit. The results remain in `/tmp/ca-agent-route/`.

The executed agent embeds clean source revision `2c5d8179193a94353b063b26248121bb6548aecc` and has SHA-256 `dd6c64a5d229e0d96c97e54bf963753bb8b38ff59359e826a58de0c531558ff3`. [Monotonic marks](marks) · [Probe stream](probes.json.gz) · [Initial agent](first.log) · [Restart on standby](restart.log) · [Cold startup](cold.log) · [Gateway neighbors](neighbors) · [Final daemon selection](selected.json).

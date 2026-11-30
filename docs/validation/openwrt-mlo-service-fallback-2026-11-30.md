# Recovering service after abrupt loss of an MLO link

Two OpenWrt kernel hwsim trials restored the same source IP's traffic through an independently associated single-link station while the failed AP link remained disabled. In the final run the first restored reply arrived **1.940 s after the fault**. The maximum gap between actual replies was **1.949 s**. All **219 of 219** probes sent after the controller confirmed the handoff returned.

| Run | Transmitted / timely replies | Largest reply gap | Fault to first restored reply |
|---|---:|---:|---:|
| First implementation | 300 / 264 | 1.849 s | 1.801 s |
| Final build, with MLD and single-link station-type checks | 300 / 262 | 1.949 s | 1.940 s |

The primary station used OWE with required PMF on a two-link Wi-Fi 7 MLD at 2412 and 2437 MHz. A separate client PHY was pre-associated using WPA3-SAE and required PMF to a separate AP PHY at 2462 MHz. The APs shared a bridge and a single HTTP listener. An independent ICMP socket bound to 198.18.78.2 kept transmitting every 50 ms throughout the fault and route change. Binding to the stable source IP allowed the socket to follow the migrated IP. Both trials had zero missed send deadlines, with a 10 ms uptime-anchor uncertainty. [First traffic receipt](evidence/openwrt-mlo-service-fallback/initial.json) · [Final traffic and interface readbacks](evidence/openwrt-mlo-service-fallback/final.json)

The controller verified TCP reachability to the same listening port from both interfaces before monitoring. After the AP abruptly disabled its second link, three consecutive TCP failures on the MLD triggered another source- and interface-bound TCP check over the standby. The existing cameshd route manager then moved the configured IPv4 address and default route. A TCP connection to the same endpoint from the migrated IP confirmed the new path. The final kernel route showed `single0`, the root neighbor entry showed its MAC, the removed AP link still reported `DISABLED`, and the impaired MLD still reported `COMPLETED`. This is a routed fallback on four simulated radios. Direct MLO survivorship remains a separate result. [Direct MLO link-loss test](openwrt-mlo-survivor-2026-11-30.md)

## Reproduce the experiment

Run `tools/vlab/vlab.py setup` on an ARM64 QEMU host, followed by `tools/vlab/vlab.py mlo-service-fallback --json recovery.json`. The runner exercises the actual ARM64 cameshd binary, checks continuing service while the fault remains active and exports the per-packet trace.

The bounded operator command for an already provisioned routed pair is:

```sh
cameshd backhaul service-fallback \
  -mlo mld0 -single single0 -address 198.18.78.2/30 \
  -gateway 198.18.78.1 -metric 100 -standby-source 198.18.79.2 \
  -service 198.18.78.1:8080 -duration 30s
```

The primary must already own the exact preferred address and default route. The separate standby source must already reach the same TCP endpoint through the standby interface. A kernel-held address lock excludes competing cameshd route owners in the network namespace. The command retains a successful move and attempts to restore the original owner if post-move verification fails. The default mesh service does not invoke this bounded experiment. Physical QSDK recovery, bridged downstream client sessions, and throughput on the recovered route remain unmeasured.

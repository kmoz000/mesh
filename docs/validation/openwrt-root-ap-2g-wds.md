# Native 2.4 GHz private backhaul AP

The opt-in root AP helper accepts `root_ap_band=2g` with `root_ap_if=auto-ath`, WDS enabled, width 20 MHz and identical control/center channel 1–13. The selected PHY must advertise AP operation, HT20 support and an unrestricted channel at runtime. Every active observable sibling must already be on that same channel, width and center. Enabled sibling APs must agree on their beacon interval. The helper refuses unknown readbacks, HT40, channel 14 and QSDK quota tuning on this profile. Set `root_ap_manage_address=0` for an independently provisioned bridge. The existing socket-owned VAP lease and vendor driver WDS/Multi-AP readbacks still apply.

On ARM64 OpenWrt 6.6.110, the unmodified guest hostapd used the config rendered by cameshd. Two simultaneous SAE/PMF four-address stations forwarded traffic from distinct downstream MACs. The private AP bridge learned each downstream on a separate WDS child. The result below is the Multi-AP backhaul run. A separate ordinary WDS run passed on the same guest. The simulator exercises Linux Wi-Fi, authentication and bridging. Qualification of the QSDK control and driver on T2 requires an on-device run.

```text
wpa_state=COMPLETED
2 packets transmitted, 2 received, 0% packet loss, time 1002ms
wpa_state=COMPLETED
2 packets transmitted, 2 received, 0% packet loss, time 1003ms
	channel 1 (2412 MHz), width: 20 MHz, center1: 2412 MHz
1 packets transmitted, 1 received, 0% packet loss, time 0ms
flags=[AUTH][ASSOC][AUTHORIZED][SHORT_PREAMBLE][WMM][MFP][WDS][HT]
A downstream=0e:22:6b:a9:30:cd FDB=ath4.sta1 station=02:00:00:00:01:00
1 packets transmitted, 1 received, 0% packet loss, time 0ms
flags=[AUTH][ASSOC][AUTHORIZED][SHORT_PREAMBLE][WMM][MFP][WDS][HT]
B downstream=d6:5f:ae:e3:21:d4 FDB=ath4.sta2 station=02:00:00:00:02:00
```

Reproduce in a disposable guest with `SIM_MULTI_AP=1 sh tools/vlab/root-ap-2g-wds.sh /tmp/cameshd /tmp/wmeshd-root-ap`.

## Bounded private T2 launcher

The separate field fixture in `tools/t2-dual-wds24-ap` prepares `br-c24w` and two private /30 addresses under an already armed, identity-verified .39 CSA guard. It uses the allocator's socket-owned numeric VAP, explicit root-only SAE file, no bridge address management by hostapd, and verified QSDK WDS/Multi-AP readbacks before publishing readiness. Its deadline precedes CSA restoration by 30 seconds. The launcher monitors the production fallback and the stock AP's idle state. A second detached watcher and a separately time-bounded child holder survive loss of the coordinating session. Cleanup checks for unexpected bridge members and addresses, then compares private VIFs, hostapd processes and private config presence against the pre-trial inventory.

The ARM64 OpenWrt guest ran the production bridge and watcher code against real kernel networking with a stand-in CSA predicate and AP process. In one run loss of the stock-idle predicate stopped the AP process and removed the bridge. In a second, SIGKILL of the primary watcher left the independent deadline operational. Both addresses and the bridge were gone afterward. The .38 hardware preflight stopped before the .39 launcher was used.

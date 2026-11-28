# Opt-in 320 MHz root AP profile for T2

The released root AP profile remains 6 GHz, channel 129, **160 MHz**, center
channel 143. `root_ap_width_mhz=320` is an experimental render option; it does
not change the QSDK radio width or qualify a 320 MHz live backhaul.

## Exact hostapd profile

For the primary channel 129, select a 320 MHz center explicitly. The proposed
first trial uses center channel **159** (6745 MHz), which contains 20 MHz
primary channels 129 through 189. Center 127 is another valid overlapping
320 MHz channelization for primary 129. The renderer checks that the primary
is a 6 GHz 20 MHz channel within the chosen 320 MHz block and rejects a 160 MHz
center such as 143 when width is 320.

```sh
wmeshd root-ap render -sae-file /etc/wmeshd/backhaul.sae \
  -output /tmp/wmeshd-root-ap-320.conf -if wmbh0 -radio wifi2 \
  -band 6g -channel 129 -center 159 -width 320
```

The output uses `op_class=137` and
`eht_oper_centr_freq_seg0_idx=159`. It omits `eht_oper_chwidth` for this 6 GHz
profile because hostapd derives 6 GHz width from the operating class. The
160 MHz default continues to emit the previously qualified `op_class=134`,
`eht_oper_chwidth=2`, and center 143. The [hostapd configuration reference](https://android.googlesource.com/platform/external/wpa_supplicant_8/+/master/hostapd/hostapd.conf)
describes this 6 GHz behavior.

The OpenWrt service passes `root_ap_width_mhz` through to the supervisor;
the packaged default is 160. The 5 GHz fallback stays 80 MHz. An operator
must set both `root_ap_width_mhz=320` and `root_ap_center=159` to opt in.

## QSDK constraints and trial gate

Read-only inspection on 28 November 2026 found both T2 PHYs advertising 320
MHz capability. The root's active `wmbh0` AP and relay's `wmbhsta0` station
nevertheless report 160 MHz. Root `wifi2.htmode=EHT160`; relay
`wifi2.htmode=EHT320` does not widen the associated AP link. Root `wifi2` also
hosts vendor APs `ath2` and `ath21`, so a radio-width change affects more than
the wmeshd BSS. This renderer cannot widen those existing VIFs on its own.
Qualcomm describes IPQ9574 320 MHz support [where available](https://www.qualcomm.com/content/dam/qcomm-martech/dm-assets/documents/Networking-Pro-1220-product-brief_87-PW326-1.pdf);
the live PHY regulatory output marks 6 GHz 320 MHz operation `NO-OUTDOOR`.
Confirm the actual installation's regulatory eligibility before any RF test.

A guarded hardware trial should:

1. Snapshot both UCI wireless configurations, BSS/client state, routes, and
   root/relay reachability. Keep independent management access and a timed
   rollback that restores the known 160 MHz root radio profile.
2. Verify the vendor QSDK Wi-Fi scripts and hostapd accept a shared `wifi2`
   320 MHz profile alongside `ath2`, `ath21`, and `wmbh0`. Stage the change in a
   maintenance window because restarting `wifi2` can drop the backhaul.
3. After applying the root radio profile, require `iw dev wmbh0 info` **and**
   `iw dev wmbhsta0 info` to report width 320 MHz, center1 6745 MHz, and a
   fresh authorized station. If either side remains 160 MHz, do not call the
   experiment a 320 MHz result.
4. Run source-bound 100 ms continuity probes, then matched single-stream and
   multi-stream TCP tests in both directions. Record receiver throughput,
   retransmits, radio PHY rates, retry/fail counters, CPU load, and vendor AP
   health. Compare with the same measurements after rollback to 160 MHz.
5. Restore 160 MHz automatically on failed association, traffic, or vendor AP
   checks. A higher PHY width alone is not evidence of higher application
   throughput or improved roaming.

The current [live 160 MHz check](../validation/t2-live-rate-check-2026-11-28.md)
measured 1084 and 1044 Mbit/s TCP receiver throughput over short four-second
single-stream runs, with zero TCP retransmits. These are a baseline, not a
320 MHz prediction.

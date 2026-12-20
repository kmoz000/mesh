# Opt-in missing-peer capture in disposable OpenWrt hwsim

The Linux ARM64 binary from commit `89d21fe` plus the same-VIF mode-gap fix
was run in the existing OpenWrt guest. The fixture used the repository's
`client-roam.sh up SAE`: `wr-root` hostapd AP, `wr-relay` hostapd AP, and a
client station pinned to the root BSSID. The exact AP-side peer was
`02:00:00:00:02:00` on `ap0` (ifindex 2). The V2 synthetic bundle's SHA-256
was `7c39c50f96254c9d0a80261172634cf07d15a0158dcfb5ee06aa19c8b876eff4`.
This was a software behavior trial, not a fading or throughput test.

The collector returned 24 of 24 scheduled two-second rows with no stderr.
Hostapd `DISABLE` returned `OK` for both APs after the marker at kernel uptime
77,274,930 ms; enable was requested at 77,280,230 ms. Hostapd briefly changed
`ap0` from AP to managed on the **same** ifindex and PHY. Samples 11 and 12,
at 77,276,930 and 77,278,930 ms, therefore recorded
`interface_mode_unavailable` with no RF payload or score. The peer returned at
sample 13 (77,280,940 ms), with RF trace sequence reset to 1. The next seven
RF rows were cold and unscored; the first post-gap score was sample 20. Both
sessions passed the production `field-v2-score current-rules-rows` replay:
10 rows with three scores before the gap, and 12 rows with five scores after.
All eight scored classes were healthy (0). The raw trace and splitter manifest
are included here.

An independent ICMP probe in the client namespace bound to source
198.18.40.2 and target 198.18.40.1 on the same kernel boot. Of 480 attempts
at 100 ms spacing, 42 consecutive attempts (sequence 183–224) had no reply:
first miss at 77,275,132 ms, last at 77,279,233 ms. The first later reply
was at 77,279,336 ms, **894 ms before** the enable marker. This early return
limits causal interpretation of the fixture's hostapd disable period, although
the independently observed service gap overlaps the two RF missing rows.
The outage was abrupt; it gives no positive gradual-degradation prediction
label. In particular, the healthy RF score just before the fault is not a
successful warning.

The guest script restored AP state, waited for both collectors, and removed
all three network namespaces. No T2 hardware was touched. Raw SHA-256 values:

| Artifact | SHA-256 before gzip |
| --- | --- |
| `rf.jsonl.gz` | `63ed3898a5337efc8aada3ceeef4d6e7498fb63f25f986f5d97c049a592fd13e` |
| `service.json.gz` | `ff7d5018c9621e38f16292cfe6e22a774bc33faa27f4869301dd4d27cf3fce70` |

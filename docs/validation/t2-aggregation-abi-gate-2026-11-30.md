# T2 private 5 GHz aggregation control gate

The root T2's installed QSDK exposes per-VIF `ampdu`, `amsdu`, `maxampdu`, `vhtmaxampdu`, `setaddbaoper`, `addbaresp`, `addba`, and `delba` configuration hooks in `/lib/wifi/qcawificfg80211.sh`. The idle 5 GHz AP and VAP getters returned `get_ampdu=64`, `get_amsdu=3`, `get_ba_bufsize=6`, `get_maxampdu=3`, `get_vhtmaxampdu=7`, and `get_he_max_ampdu_len_exp=3`. The [target readback](t2-aggregation-abi-root-2026-11-30.txt) records the exact values and the installed script lines.

These are configuration values, not a measured peer Block Ack agreement. The installed script and exposed debugfs do not define the units or accepted ranges of `ba_bufsize` and `ampdu`, nor expose a per-peer negotiated BA window or an exact reset proof after changing a private VAP. In particular, `get_ba_bufsize=6` cannot safely be reported as a measured 64-MPDU window. No aggregation setting was written and no 5 GHz RF trial was started. A controlled A/B/A requires the vendor ABI definition and an effective peer-level readback first.

The fallback prospective 6 GHz forecast/service campaign is owned by the root traffic runner and relay operator. This inspection introduced no traffic load, radio configuration, or endpoint mutation.

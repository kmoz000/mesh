# Protected T2 handoffs with 90edad12

**Native handoffs succeeded in 0 of 2 attempts.** Both targets ultimately authorized the station with protected management frames and carried source-bound TCP after the candidate issued DISCONNECT and recovered. The additional wait extended both measured gaps compared with the preceding build.

| Requested move | Target association attempt to DISCONNECT | First target EAPOL M1 after DISCONNECT | Root request to target authorization | Root TCP gap, 90edad12 | Root TCP gap, 71d5a136 |
| --- | ---: | ---: | ---: | ---: | ---: |
| A → B | 429.829 ms | 853.285 ms | 1.37 s | 2.162452 s | 1.307715 s |
| B → A | 421.969 ms | 866.635 ms | 1.38 s | 2.065764 s | 1.232618 s |

The relay verified the clean ARM64 SHA256 and revision specified in [the prospective protocol](protocol.md). Its dedicated supplicant wrote the root-owned private mode-0600 DEBUG file passed to both candidate invocations. Before either invitation, the source association supplied a real `Trying to associate with <target> (SSID='camesh-trial-local' freq=2417 MHz)` record with the supplicant timestamp and `csta24` prefix. The first and second monitors armed at byte offsets 64781 and 125754. Each invocation reported `authorized target with unpinned network policy`. The relay trace recorded no target EAPOL M1 before either explicit DISCONNECT.

The root ran the same 2417 MHz, 20 MHz single-radio private SAE/PMF pair and controller binary as the preceding run. The station initially selected A, so the first direction was the reciprocal of the first direction on the prior build. Each direction has one measurement per build. A preliminary fixture startup rejected the temporary credential's archive-preserved numeric owner before creating either BSS. The next setup used a root-owned mode-0600 copy with the original digest. That setup carried both invitations.

The root independently matched 514 target-B replies before the reciprocal request and 244 target-A replies before capture ended. Final status observed A authorized 29 s after its connection. Both root BSSs, the private bridge/address and the credential stage were removed; original boot, wireless configuration digest, stock 2417/20, Ethernet carrier and independent mesh reachability were verified. Run `python3 analyze.py` from this directory to regenerate [the exact matched TCP gaps](attempts.csv). [Prior build and replay](../t2-managed-roam-71d5a136-2026-11-30/README.md).

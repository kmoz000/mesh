# RF-only MLO member-loss preflight (2026-11-30)

The corrected simulation delivered 19 of 80 probes during a frequency-selective outage. In the original run, association failed before the fault could start. Both runs are recorded below.

The disposable OpenWrt hwsim guest on localhost:2222 ran Linux 6.6.110. A
control fixture using `mac80211_hwsim radios=2 channels=1 mlo=1
multi_radio=1` formed an OWE/PMF MLD across 2412 and 5180 MHz, reported
`valid_links=0x3 active_links=0x3`, and completed source-bound traffic in
both directions without wmediumd. The same two-band configuration with
wmediumd did not associate. The process logged `REGISTER SENT!` followed by
201 kernel `HWSIM_CMD_FRAME` (`cmd 2`) `EINVAL` responses to cloned receiver frames, with zero
`CA_RF_DATA` records. The station did not reach `wpa_state=COMPLETED` in the
10-second startup bound. The script exited before creating its RF-drop marker
or starting the post-association probe.

An earlier same-band two-channel fixture could not use wmediumd at all:
`HWSIM_CMD_REGISTER` returned `EOPNOTSUPP` with `channels=2`. The hwsim
userspace-medium registration path explicitly refuses more than one channel
per radio. The multi-radio two-band fixture cleared that registration guard
and logged the `cmd 2` responses above. The original log does not identify which receiver check rejected each frame. TX status is command 3.

The raw `medium.log`, AP link configurations, medium configuration and
`preflight.sh` are preserved here. The test wmediumd binary SHA-256 was
`d8ba811f16b262d8c1ca5e0efde54b334cd4c932f07d222078fd78c0f8114fb1`.
The guest cleanup removed both network namespaces and the hwsim module; no
drop marker or wmediumd process remained. Physical T2 routers were untouched.

## Corrected receive-path trial

The healthy two-link MLD associated with OWE, required PMF and Wi-Fi 7. In one four-second simulated outage on its payload-carrying 5180 MHz member, **19 of 80 source-bound ICMP requests received replies during the outage**. The station reported both link masks as `0x3` throughout the snapshots. Both AP links stayed enabled. The longest run of unanswered probes covered seven 50 ms intervals. [Per-probe results and association snapshots](rx-repair/fault-evidence.tgz)

| Phase | Requests | Replies |
|---|---:|---:|
| Before suppression | 60 | 60 |
| Strictly within suppression | 80 | 19 |
| After suppression | 178 | 178 |
| Within 20 ms of an edge | 2 | 2 |

The guest marked suppression at uptimes 85,288,540–85,292,570 ms. All 19 successful requests in the strict window also received their replies inside that window. The medium suppressed 102 frames on 5180 MHz. Between the first and last suppressed frames, it logged 61 data frames on 2412 MHz with delivery enabled. The analysis excluded 20 ms on either side of each marker, exceeding the probe clock's reported 10 ms anchor error. One trial establishes partial payload survival on this simulator. [Phase counts](rx-repair/result.json)

Starting the medium before the VIFs allowed it to log the kernel's radio and link-address announcements. Both AP BSSIDs resolved correctly. The original medium saw unicast authentication with rate index 0 and an attempt count of 0. The MLO-capable hwsim radio advertises hardware rate control. With no attempts scheduled, these unicast frames never reached the peer's receive injection path. For this two-radio fixture the repair models one basic-rate attempt when the hardware supplies an empty retry budget. Existing nonempty retry plans, packet-error calculation, frequency checks, receiver validation and association security are preserved. Ten cloned-receiver errors still appeared during the successful run. The evidence does not attribute each error to a particular kernel check. [Unmodified retry-plan observations](rx-repair/unfixed-events.txt) · [Test-medium patch](rx-repair/wmediumd.patch)

Reproduction uses OpenWrt 24.10.4, Linux 6.6.110 and mac80211 backports 6.12.52. Apply the test patch to wmediumd commit `717e5d7fcc23eecbc8e32bd897a8fd4b1e3ba640`, build for the guest and place it at `/tmp/ca-rx-medium-fixed`. Place the repository's arm64 `tools/t2-probe` at `/tmp/ca-t2-probe` and run the trial on a dedicated hwsim guest. The exercised binaries had SHA-256 digests `2eae2328c2445c96d139118bf4e719a2c7b94ff36e0cbe40daf6b873816c40fc` and `aa788b3f9bb6bfc95dc4a6a6f31f08588731a4b85d690fbf398e3461b527ad21`, respectively. The final readback confirmed removal of both namespaces, the hwsim module, the medium process and the fault markers. [Trial script](rx-repair/trial.sh) · [Cleanup receipt](rx-repair/cleanup.txt)

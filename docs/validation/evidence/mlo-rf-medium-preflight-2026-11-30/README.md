# RF-only MLO member-loss preflight (2026-11-30)

Outcome: **invalid for a member-survival claim**. No RF fault was applied. The
medium did not preserve the healthy baseline association, so there was no
payload-carrying link to isolate.

The disposable OpenWrt hwsim guest on localhost:2222 ran Linux 6.6.110. A
control fixture using `mac80211_hwsim radios=2 channels=1 mlo=1
multi_radio=1` formed an OWE/PMF MLD across 2412 and 5180 MHz, reported
`valid_links=0x3 active_links=0x3`, and completed source-bound traffic in
both directions without wmediumd. The same two-band configuration with
wmediumd did not associate. The process logged `REGISTER SENT!` followed by
201 kernel `HWSIM_CMD_TX_INFO_FRAME` (`cmd 2`) `EINVAL` responses, with zero
`CA_RF_DATA` records. The station did not reach `wpa_state=COMPLETED` in the
10-second startup bound. The script exited before creating its RF-drop marker
or starting the post-association probe.

An earlier same-band two-channel fixture could not use wmediumd at all:
`HWSIM_CMD_REGISTER` returned `EOPNOTSUPP` with `channels=2`. The hwsim
userspace-medium registration path explicitly refuses more than one channel
per radio. The multi-radio two-band fixture cleared that registration guard
but hit the `cmd 2` failure above. The exact kernel-side cause of `EINVAL`
was not isolated, and the medium result does not say whether an established
MLO association would survive a link-specific RF outage.

The raw `medium.log`, AP link configurations, medium configuration and
`preflight.sh` are preserved here. The test wmediumd binary SHA-256 was
`d8ba811f16b262d8c1ca5e0efde54b334cd4c932f07d222078fd78c0f8114fb1`.
The guest cleanup removed both network namespaces and the hwsim module; no
drop marker or wmediumd process remained. Physical T2 routers were untouched.

Next valid experiment requires a medium fixture that first passes the same
two-link association and independent payload baseline while logging actual
per-link RF frequency, then selectively removes delivery on the observed
payload-carrying link without stopping either AP or the station.

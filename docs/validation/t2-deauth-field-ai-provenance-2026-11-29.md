# Candidate 22 field AI label provenance audit

The ten-trial AP deauthentication campaign has a relay status capture, a
same-boot relay source-bound probe, and root fault markers. The original
field auditor rejected the relay probe because 10 of 6,000 scheduled sends
failed locally with `network is unreachable` while the route was absent. The
auditor now checks the per-sample send errors against the aggregate 5,990
transmitted count instead of discarding the trace or counting those ten as
transmitted packet loss. It still requires valid scheduling, monotonically
ordered samples, matching boot IDs, and a complete recovered outage.

Running `audit_injected_campaign.py` on the preserved campaign artifacts
found 10 root fault commands with association-down markers. The relay probe
had two runs of at least three unanswered scheduled probes, aligned with
injected trials 2 and 4 by 689 and 489 ms using the second-resolution root
UTC markers. The general path-label audit would produce eight positive
precursor rows from the 300 relay status samples. All eight are for the two
forced deauth events and are **withheld from natural-fault training and
accuracy evaluation**. The other eight injected trials had no three-miss
outage in the relay-source probe under its one-second reply window. This does
not contradict the separate 100 ms root-source recovery measurements.

The V2 replay accepts the 300 status rows and emits 298 link-feature rows;
two rows have no link. It reports 10 counter resets, no sequence/window gap,
and missing TX/RX duration and survey in all 298 link rows. The deauth fault
is abrupt and externally induced, with no natural RF degradation precursor.
The model was not running, and this set has no held-out natural positive
event. Field outage recall, lead time and false-alarm rate for V2 remain
unqualified.

The three inputs match their previously published SHA-256 manifest in
`t2-candidate-22c49f1-deauth-2026-11-29.sha256`:

| Artifact | SHA-256 |
| --- | --- |
| Relay status JSONL | `0bafe75fedf7970357fdead8b3a6dc090a624d50305ff68589ffe681b98022f4` |
| Relay probe JSON | `8f16b8d9747ef82318c22c27732a0c47552f29db1280795c8af07fb001ef1a12` |
| Root event markers | `7978c6fb36b2788a83f1c1efdd63fa47d5e2c83e9f7efa3d53d42a33e9a09d58` |

The raw files remain in the integration worktree's ignored
`build/deauth-campaign/build/c22nov29b/` directory. The audit code is
reproducible, but this document alone does not substitute for those files.
Future `field-ai-capture` runs record a per-row uptime uncertainty bound by
bracketing each status read; the earlier capture has no such field. A useful
field accuracy cohort still requires non-injected fault histories across
devices and sites, synchronized same-device traffic labels, actual V2 model
scores, and a device/time holdout frozen before fitting.

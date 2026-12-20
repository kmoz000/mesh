# Bounded V2 shadow adaptation — 29 November 2026

The new `internal/predict` adapter can adjust only the 27 output-head
parameters of a frozen V2 model. It has **no daemon hook, TLV change or link
action**. The deterministic link rules, topology and traffic path remain
authoritative. This is an offline/tested component awaiting an independently
verified local outcome feed and held-out field qualification.

An update requires an exact same-kernel-boot, radio, peer, interface and
source/target match between a local high-confidence deterministic event and
raw `t2-probe` JSON from its strict `-adaptation-evidence` profile. The adapter
parses all 100 ms probe samples, checks route readback at both endpoints,
kernel boot continuity, uptime-derived run sequence, timing,
transmitted/replied counts and zero local send errors, and
accepts only:

- a natural, attested three-miss outage beginning **2–10 seconds after** a
  failing deterministic proposal, with a later reply; or
- a complete **zero-loss** probe window spanning at least 12 seconds after a
  healthy deterministic proposal.

The measured uptime uncertainty censors boundary cases. Missing TX rate,
packet, retry or failure counters refuse an update; missing duration, survey
and GPS remain explicit and do not become zeros or incident labels. Suspected
jamming, association attacks, injected faults, model-influenced actions,
unverified radio actions, local probe errors and deterministic/probe
disagreement all refuse training. The caller's old action-free boolean has
been removed. A versioned same-boot local action journal must cover the full
proposal and probe window with no actions or gaps. The [daemon parent-trial journal](parent-action-journal-2026-11-29.md) now
records its own Join, Commit and Restore calls. Its partial coverage of local
interventions still leaves field updates disabled. The
adapter never trains from its own
predictions or from `suspected` incident wording. Without independent
attribution, congestion and RF anomalies retain **unknown cause**.

The integer update changes only two output rows and biases by at most 2 Q8.8
units per accepted incident. Each parameter stays within ±32 of the frozen
base. A separate frozen holdout must contain both healthy and outage examples;
any candidate that increases its hinge loss is discarded. The previous head
can be restored with a durable rollback. Accepted updates are atomic, synced,
versioned and checksummed, with the base/schema hashes, monotonic outcome
sequence and raw probe/event/action-journal SHA-256 recorded. The store refuses symlinks,
unsafe permissions, corruption and a different base model. A 15-minute
minimum commit interval allows at most 95 normal writes per UTC day, reserving
one write for rollback. The checksum detects accidental changes; it is not an
authentication mechanism against a compromised local root account.

The [synthetic replay report](evidence/ai-online-shadow-sim/report.json) is
reproduced by running the specified Go test. It records 3 bounded updates,
3 refused suspected-attack windows, 4/4 clean holdout correct before and
after, and 2/4 on an adversarial holdout whose healthy congestion and attack
rows have indistinguishable features. That 50% adversarial result is an
explicit ambiguity, not proof of attack detection. Tests also cover GPS
missing while traffic evidence is valid, poisoning, local send/probe loss,
replay after restart, state tampering, rollback and wear limits. All numbers
are **synthetic unit-test results**, not field AI accuracy.

The hardware gate remains: collect natural positives and quiet negatives on
multiple devices/sites with exact same-boot agent features, source/device
bound probe samples and action-free event journals. Freeze a V2 base and
device/time holdout before adaptation. Verify model and adapter versions,
probe/event digests, feature missingness, event recall, lead time,
calibration, false alarms per router-day and rollback behavior on that held
out field data. A GPS outage or suspected RF attack alone must remain an
unknown incident and cannot supply a positive training label.

# Incident status contract

`internal/incident.Classify` is deterministic, read-only status logic. It does not alter parent selection, forwarding, radio state or client steering. Its JSON-ready `Status` includes exact node boot, sample time, radio and peer, GPS state, explicit RF presence mask, observation reason, evidence completeness and suspicion level. `CauseKnown` remains false: these signals do not identify an attacker or prove why a channel is busy. The separate AI adapter may record this status as provenance, but must use independent source-bound traffic evidence for an outage or recovery label.

## GPS dependency audit

The agent's GPS source reads the vendor fix file and sends either no position record (reporting disabled) or a record whose `PositionValid` flag distinguishes a fix from no lock. The controller caches the record. `cmd/wmeshd/roles.go` and `status_json.go` use it for display and distance estimates. The rootward parent planner, candidate eligibility, forwarding checks and route selection do not read position fields. GPS loss therefore affects location status but must not stop deterministic forwarding.

The existing wire record cannot distinguish a missing vendor fix file from a receiver that is indoors without lock once GPS reporting is enabled: both produce a present record without `PositionValid`. The status contract calls this `gps_degraded`; it does not infer jamming. A configured expectation plus no authenticated position report yields `gps_unavailable`. Unknown HDOP (`0`) is not interpreted as a perfect fix.

## RF and management evidence

Current v2 Reports carry radio noise and busy percentage and link RSSI/retry summaries, but `0` can mean either missing or measured zero for busy/retries. `LinkAnomaly` is a link-health classification, not attack attribution. A caller must supply explicit `HaveBusy`, `HaveRetry`, `HaveNoise`, `HaveRSSI`, association and PMF-policy readback bits before the classifier considers those signals complete. With only the present Report schema, sustained RF suspicion must remain `unknown` unless a local collector provides those presence bits independently.

Three current samples over at least two seconds, no gap greater than three seconds, one exact boot/radio/peer and several simultaneous symptoms are required. Sustained high busy time with normal noise is `channel_congestion_observed`; sustained high noise, busy time, retries and low SNR is `rf_interference_suspected`. Neither proves intentional jamming. A suspected management-frame attack requires a separate monotonic counter of unprotected deauthentication attempts while PMF is required, two positive intervals, and no planned roam or radio reset. That counter is not collected by the current daemon, so this branch cannot assert that state in production yet. Counter absence, reset, cross-boot samples and a lone spike fail closed to `unknown`.

[NIST SP 800-94](https://tsapps.nist.gov/publication/get_pdf.cfm?pub_id=50951) cautions that anomaly detectors can generate false positives and distinguishes physical RF denial from protocol attacks. [Cisco's PMF guide](https://www.cisco.com/c/en/us/td/docs/wireless/controller/9800/26-1/configuration-guide/wl-26-1-cg/configuring-802-11-w/802-11w-pmf.html) describes protection of robust management frames; PMF cannot establish that RF energy is malicious. The labels here therefore say *suspected* and never name an attacker.

## Hardware gate

Before exposing RF/association suspicion as a live status field, collect explicit survey and station counter-presence flags, per-radio freshness, PMF policy and protected-management rejection counters from QSDK/hostapd readbacks; bind each observation to the authenticated node boot and exact BSSID. Replay benign congestion, hidden-node interference, router restart, normal roam, stale GPS, and controlled management-frame tests. Validate false-positive rates against independent spectrum and packet evidence. None of those hardware claims are made by this package's synthetic tests.

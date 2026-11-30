# Private AP recovery with per-member commands

The owner receipt selects ordinary hostapd commands using `"control_backend":"per_member"`. Existing receipts use the grouped backend. The operator must supply the same private process, configuration, BSSID, interface and independent fallback receipts required by the grouped recovery. Each mutation requires an affirmative reply. A fresh owner and station readback must account for the expected state of both members before the next command. The higher link ID is disabled first and enabled last. If the foreground dies mid-sequence, the existing detached watcher enables only the missing members. No command failure triggers a backend switch.

An ARM64 OpenWrt hwsim guest with hostapd 2.11 ran the production CLI and normal leaf agent on 2412/2437 MHz, with an independent 2462 MHz SAE/PMF standby. Each row represents a separate injected fault. Timings use guest uptime from fault injection to the observed milestone.

| Fault | Standby selected | AP reset observed | Primary route and fresh HTTP |
| --- | ---: | ---: | ---: |
| Member 0 | 1.80 s | 3.47 s | 16.11 s |
| Member 1 | 1.74 s | 3.39 s | 16.01 s |

Both AP controls reported the same authorized PMF leaf at their original BSSIDs. The leaf reported both link IDs, valid and active masks of 0x3, a restored service route, and HTTP 200 on a fresh primary-only TCP connection. The independent management path replied in both cases. The AP reset involves an intentional outage on the primary radio. Standby served traffic during recovery.

An injected process exit after the first ordinary DISABLE left exactly member 1 down at guest uptime 15225.98. The watcher restored it by 15233.83. The normal leaf rejoined both BSSIDs and fresh primary-only HTTP returned 200. The fault-injection build uses the `ap_recovery_fault_inject` build tag and is exclusively for disposable fixtures.

To reproduce in the existing fixed-BSSID fixture, run `AP_RECOVERY_BACKEND=per_member sh spec.sh` after `up-host`, then `AP_FAULT_MEMBER=0 AP_VERIFY_FINAL=1 sh guest.sh`. Recreate the fixture for member 1. To exercise the detached watcher, supply its test binary path in `AP_RECOVERY_CONTROLLER`, set `AP_PARTIAL_CRASH=1` and keep the ordinary binary as the leaf agent. The guest runs used the normal binary SHA256 `b22138f4ccdedd0bc2e9d22f15022b03bde2b6ae412de6f3a499824f119f0214` and the injection binary `cd714c2a63c5cc0861cf93615301e4da9a34ace87f82628881fbe3b2c8cec7e4`.

These measurements apply to this hwsim control and forwarding fixture. Stock T2 ownership, per-link STATUS identity fields during a fault and real service restoration require separate hardware qualification. [Member 0](per-member-link0.txt) · [Member 1](per-member-link1.txt) · [Partial foreground crash](per-member-partial-crash.txt)

With the supervisor running before the fault, the fixture also disabled both members between observations. It paused the supervisor while the normal leaf selected standby, then resumed it. The supervisor observed both BSSes disabled and issued enable-only recovery. The independently forwarded service interruption was 1.65 s at 50 ms probe spacing (33 missing replies out of 700). Standby HTTP succeeded, and both BSSIDs returned with an authorized PMF station. A later source-bound primary HTTP transaction succeeded after the leaf moved the route back. The first primary HTTP attempt immediately after AP enable timed out. This guest case exercises service recovery from the endpoint state seen in T2 case M5. It does not establish uninterrupted MLD association or T2 control compatibility. Run with `AP_FAULT_MEMBER=both AP_VERIFY_FINAL=1` using the per-member receipt. [Guest readbacks](both-disabled.txt)

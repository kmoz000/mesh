# T2 production qualification gates

These are the acceptance checks for full-feature MLO, wired failover, and
field-AI qualification, not claims that they have passed. The
[v0.1.0 scope](v0.1.0-remote-scope.md) covers the remotely validated
single-link control plane only. Record the exact running binary SHA-256, firmware build,
kernel, radio configuration, and source digest on both routers for every run.
The current evidence and remaining work are tracked in the
[release critical path](t2-release-critical-path-2026-11-28.md).

## Preconditions and rollback

1. Restore the relay's independent management or console path. Verify SSH to
   both devices and a traffic endpoint beyond each device before changing a
   binary. The 26 November backhaul trace shows that ICMP to `10.98.98.2`
   alone is insufficient: TCP 22 refused connections while the overlay tunnel
   remained down.
2. Save the running binaries, service environment, routes, addresses, bridge
   ports, hostapd/supplicant status, and firewall configuration. Install the
   candidate to a separate path, start it under supervision, and compare its
   hash with the build manifest. Restore the saved binary and config if any
   baseline check fails.
3. For every fault, arm a router-local watchdog that restores the AP or wired
   port independently of SSH. Do not begin the next trial until both routers,
   the controller graph, and external traffic have returned to baseline.
4. Stop qualification after a persistent management outage, duplicate
   backhaul IPv4 address, ambiguous default route, bridge loop, reboot, or
   watchdog failure. Preserve raw logs and roll back before another trial.

## Measured gates

Run at least ten trials per condition after a warm-up, with a 100 ms external
traffic probe and synchronized monotonic event markers. Report every trial,
including failures, plus median, 95th percentile, maximum no-answer run,
packet loss, selected path, and time to return to baseline. A missing probe
or unsynchronized trace is an invalid trial that must be repeated.

| Condition | Pass criterion |
|---|---|
| One AP-side MLO link disabled for 8 s | Relay and downstream traffic recover within 5 s of fault; no tunnel remains down after AP restoration; management remains available through the alternate path. |
| One AP-side MLO link disabled for 35 s | Single-link fallback and the relay's backhaul address/default route are selected within 8 s; external overlay traffic resumes and continues while the AP link is down; MLO return does not strand the tunnel. |
| Associated MLO with one surviving link | The surviving link continues forwarding without a forced whole-association restart; after the missing link returns, full MLO capacity is restored or the reduced-capacity state is explicitly reported. |
| Wired uplink removed, then restored | Four-address Wi-Fi forwards client traffic within 5 s; bridge has only the selected uplink; wired restore completes within 5 s without a loop or duplicate forwarding path. |
| Relay lost with an alternate parent AP | Leaf selects the alternate AP and resumes client traffic within 10 s; controller marks the lost relay stale while leaf reports continue. |
| Daemon, supplicant, and AP restarts | Service recovers within 10 s, configured addresses/routes remain unique, and no device reboots. |
| Authenticated control plane | A wrong-key agent cannot become fresh or alter the graph during each fault sequence. |

The limits are release targets for unattended service. The old-binary T2
35-second AP fault failed them: root-to-relay traffic missed 22 one-second
probes, and the relay overlay did not return. Passing mac80211_hwsim or veth
tests does not satisfy these hardware gates.

The [published alpha.8 on two T2s](t2-production-air-client-root-2026-11-30.md) met the wired-loss and return timing targets for a real Wi-Fi client in ten physical carrier cycles. Captures showed each transaction on a single uplink. The stock LANs were preserved. A [separate matched-MTU run](t2-production-air-client-mtu-root-2026-11-30.md) verified default-MSS TCP in both directions over each uplink. The 2.4 GHz fronthaul had a 30 Mbit/s TDMA limit.

## Prediction and efficiency gates

Keep the neural model optional until labelled T2 RF histories cover normal
links, congestion, weak signal, interference, and real outage precursors.
Freeze a held-out device/time split before training. Report false alarms per
router-day, outage recall, lead time, calibration, and the deterministic-rule
fallback under missing features. Synthetic-game accuracy is only a software
regression check. Measure daemon CPU, memory, and packet processing latency on
both T2 devices under the traffic and fault runs; retain Go unless a measured
hotspot warrants a lower-level implementation.

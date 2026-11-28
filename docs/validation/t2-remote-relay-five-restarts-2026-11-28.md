# Remote-only T2 relay daemon restart trial — 28 November 2026 UTC

Five consecutive relay `/etc/init.d/wmeshd restart` trials ran at 21:24:03–29
under a detached 35-second router-local service watchdog per trial. Existing
`S99wmeshd` boot autostart remained installed. No radio, UCI, route, AP, or
binary was changed. Both routers retained their boot IDs and exact deployed
candidate22 ELF SHA-256 `3812687cfa8ee64d4b6156039289b8131edf21e54a5983cc63dec4f1657665fe`.

The root-to-relay and relay-to-root source-bound ICMP probes each sent 1,200
requests at 100 ms, starting 21:23:44 UTC. **Both received 1,200/1,200**, with
`timing_valid=true`, zero scheduler misses, zero late replies, and no unanswered
run. The validated probe binary SHA-256 was
`a79fa6d11ef9a55312271395146cfe2d51bf7bbd1461e7448e9bfc5cb81b81fb`.
The host overlay capture with 500 ms reply timeout received 1,799/1,800 from
root and 1,798/1,800 from relay; its three misses were isolated. The host
capture lacks per-packet UTC timestamps, so those misses cannot be aligned to
restart events. An initial attempt used unavailable BusyBox `setsid`, started
no probes or restarts, and was discarded before this trial.

Every restart returned to a live single relay PID, a healthy root controller
graph, `selected_path=single`, controller alive, exactly one `10.98.98.2/30`
on `wmbhsta0`, and the original `eth0` default. The relay boot, daemon,
config, and service hashes matched their pre-trial values. No local watchdog
fired or active marker remained. Procd briefly reported old and new daemon
PIDs together during each restart; the final live PID was 23874. All events,
status snapshots, and raw traffic traces are in [compressed evidence](evidence/remote-relay-restarts/)
with raw and gzip SHA-256 values in `SHA256SUMS.txt`.

This establishes five healthy single-link relay daemon restarts on this T2
pair. It does not establish MLO link-fault survival, wired client failover,
loaded traffic, or field neural-model accuracy.

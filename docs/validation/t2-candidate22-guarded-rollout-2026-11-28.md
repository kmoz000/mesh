# Candidate22 guarded T2 rollout — 2026-11-28 UTC

This record covers a binary-only, relay-first then root-second rollout on the
two Qualcomm T2 routers. It establishes a successful guarded upgrade of this
candidate on the existing single 6 GHz backhaul. No radio, UCI, AP service, or
network configuration was changed, and no link fault or reboot was induced.

## Artifact identity

The source was clean commit `610e7c7903b7d6cf26e8417ae9f88e507b5974c8`.
The [ARM64 CI run](https://github.com/kmoz000/mesh/actions/runs/46185932418)
produced `wmeshd-linux-arm64.tar.gz` with SHA-256
`2154a05b198ccbd79479d1d39a5fb27432eea75030b244305497b59d63763bab`.
Its `BUILD.txt` records that exact commit and `source_dirty=false`; its
`bin/wmeshd` SHA-256 is
`3812687cfa8ee64d4b6156039289b8131edf21e54a5983cc63dec4f1657665fe`.
Both staged `/tmp` binaries matched that hash and passed `selftest`. Both
installed daemons previously matched candidate21 SHA-256
`699a033b2d48ae82d8534aa7fa271318a1b410e9e7643211c624935eaa86c73c`.
The validated `/tmp` probe binary matched SHA-256
`a79fa6d11ef9a55312271395146cfe2d51bf7bbd1461e7448e9bfc5cb81b81fb`.

## Traffic measurements

Each source-bound probe sent one ICMP request every 100 ms. Every trace below
reported `timing_valid=true`, zero scheduler misses, zero late replies, and
zero unanswered requests. The raw JSON and host overlay traces are compressed
in [candidate22-rollout evidence](evidence/candidate22-rollout/); their raw and
compressed SHA-256 digests are in its `SHA256SUMS.txt`.

| Phase | Source → target | Sent / received | Trace start UTC |
| --- | --- | ---: | --- |
| Before rollout | root `10.98.98.1` → relay `10.98.98.2` | 200 / 200 | 20:30:24.470 |
| Before rollout | relay `10.98.98.2` → root `10.98.98.1` | 200 / 200 | 20:30:24.482 |
| Relay upgrade | root → relay | 900 / 900 | 20:31:33.475 |
| Root upgrade | relay → root | 900 / 900 | 20:35:22.440 |
| After both commits | root → relay | 200 / 200 | 20:38:25.452 |
| After both commits | relay → root | 200 / 200 | 20:38:25.456 |

An independent host overlay `fping` capture at 100 ms spacing recorded
**2000/2000 replies from each router** during the relay upgrade window. During
the root upgrade window, it recorded **1998/2000 root** and **1999/2000
relay** replies. Its three misses were isolated, with no sustained gap: root
at 20:35:18.838 UTC, relay at 20:35:19.151 UTC, and root at 20:35:36.540 UTC.
The first two preceded the root upgrade probe, which began at
20:35:22.440 UTC. The last fell during the guarded root installation, between
approximately 20:35:34.8 UTC (guard process start) and 20:35:37.2 UTC (new
daemon process start). Those two process times are inferred from router
`/proc` ticks and wall clock with about one second of uncertainty. The
source-bound backhaul probe received all 900 replies across that interval.

## Guarded sequence and final state

The relay trial used `TRIAL_ID=relay22_610e7c7`, `ROLE=relay`, and the
existing candidate12 local timer plus early boot rollback guard for 900
seconds. The installer took a verified snapshot, armed both guards, passed its
local checks, and started candidate22 as PID 11956. The 90-second probe and
post-install checks passed before the trial was explicitly committed. The
`committed` marker exists; the active marker, guard PID/ready files, boot
service, and `S15` boot hook were removed.

The root followed with `TRIAL_ID=root22_610e7c7`, `ROLE=root`, and the same
900-second guard. It passed its local checks and started candidate22 as PID
6404. After its 90-second probe and post-install checks passed, the root trial
was explicitly committed and disarmed in the same way. Both BusyBox watcher
shells remained asleep after commit sent `TERM`; each was removed after its
durable commit and boot disarm were verified. No rollback was invoked.

Final live `/proc/PID/exe` and installed ELF hashes on both routers equal
candidate22 `3812687c…`. The root boot ID remained
`f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35`; the relay boot ID remained
`ca6c9a17-1b59-4e82-9844-dee69d2c5a70`. The root custom UCI config SHA-256
remained `c396ec441d2ad65917b62b1443840f00a63887dd18d94ac79da970f275f6337d`.
The relay custom UCI config SHA-256 remained
`c35691bb8442673e24993cf094a201d13df31c2f8dac2ae2106518431fe37711`.
The daemon service SHA-256 remained
`a3f0ce8e57ea63b843c9f94b72d7e7f8a5389354008509550e8b0486c96e35f1`
on both devices. The root AP service and helper hashes remained
`c8c700962939c961bdaf4a7584865f794e9e6f19a8ee3c5ebf9b0e04357aaf1c`
and `b787b8978f3cd4103803c1f980500efc9932d8e5a998f7011ff39e2ede74af90`.

The root still reported one active node and kept `wmbh0` in `br-lan`, with
exactly one `10.98.98.1/30` address. The relay still reported
`selected_path=single` and its controller alive, with exactly one
`10.98.98.2/30` on `wmbhsta0`. Both retained their `eth0` default route and
SSH access. The two 20-second post probes then passed in both directions.

This trial establishes the candidate22 binary rollout and healthy-link
continuity on these two devices. It does not qualify multi-link single-link
survival, wired uplink failover, loaded traffic, or reboot recovery.

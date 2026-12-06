# One-shot no-traffic clock host admission (source only)

`LIVE_ADMISSION` remains `False`. The fixed attempt token is
`a7a5f99f61fa6729b084f9fc9c192208`; it is a replay latch, not an
authentication secret. A separate reviewed source change must set admission
to `True`. That change must be tested and hashed before any target action.

The host requires `/Users/kimo/.local/state/wmesh-clock-attempts` to exist,
owned by the invoking user and mode `0700`. Before its first SSH, it creates
`a7a5f99f61fa6729b084f9fc9c192208.json` there with `O_EXCL`, mode `0600`,
and fsyncs the file and directory. Any failure consumes the token; no retry
with a new output directory is permitted. The exact fresh output path is
`/Users/kimo/wantasticmesh/docs/validation/evidence/t2-clock-target-a7a5f99f61fa6729b084f9fc9c192208`.

Reviewed invocation shape, **do not execute while admission is disabled**:

```sh
python3 /tmp/wmesh-clock-host-source-20261205/tools/t2-matched-clock-host-v1.py \
  --run-token a7a5f99f61fa6729b084f9fc9c192208 \
  --key /Users/kimo/.ssh/wantastic_t2_lab_rsa \
  --known-hosts /Users/kimo/wantasticmesh/docs/validation/evidence/t2-matched-inert-preflight-verify5-2026-12-05/known_hosts.pinned \
  --known-hosts39 /Users/kimo/wantasticmesh/docs/validation/evidence/t2-relay39-readonly-auth-2026-12-05/known_hosts.pinned \
  --leaf /Users/kimo/wantasticmesh/docs/validation/evidence/t2-matched-clock-leaf-vm-run47577444744/clock-leaf \
  --udp /Users/kimo/wantasticmesh/docs/validation/evidence/t2-matched-udp-clock-arm-run47574439106/t2-matched-udp-clock-arm/t2-matched-service-udp-clock \
  --rtt /Users/kimo/wantasticmesh/docs/validation/evidence/t2-matched-service-static-arm64-2026-12-05/binaries/t2-matched-service-icmp-rtt \
  --guardian /tmp/wmesh-clock-host-source-20261205/tools/t2-matched-clock-guardian-target.sh \
  --init-template /tmp/wmesh-clock-host-source-20261205/tools/t2-matched-clock-guardian-target.init \
  --out /Users/kimo/wantasticmesh/docs/validation/evidence/t2-clock-target-a7a5f99f61fa6729b084f9fc9c192208
```

Before an activation review, repeat the target read-only boot, route, bridge,
procd, SSH identity, .39 direct, root WAN and .51 wired checks. On .51 prove
at least 64 MiB `/tmp` free and stable rsyslog fd/inode; stop below 48 MiB.
The host also pins the existing logrotate config and hourly crond command,
requires `logrotate -d` to handle zero logs, and refuses the top-of-hour cron
window. Any changed config, daemon identity, route or management probe
quarantines the attempt. Verify the archived binary paths and target tools
under the same boot; a successful clock readback is only an ABI observation.

The copied target guardian/init source, the mocked host contract and the
disposable VM results are separate evidence. The first target clock result
does not qualify the older pilot UDP flow binary, MLO, transmit-power
actuation or parent optimization. Uncertain cleanup remains a retained
stage and a manual recovery decision; it is never replayed automatically.

After a fault, the host shares a 20-second monotonic deadline across SSH
readbacks and local process drains. This is a best-effort budget, not a hard
host wall-time guarantee: process creation, filesystem sync and process-table
reads can exceed their expected duration. The independent device guardian
remains the terminal cleanup owner; no live admission is enabled by this
host budget alone.

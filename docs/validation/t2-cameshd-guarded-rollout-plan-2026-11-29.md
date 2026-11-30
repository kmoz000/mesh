# Guarded T2 `cameshd` rollout plan (read-only preparation)

## Status and exact baseline

**Rollout HOLD.** A clean local archive
was built from exact integrated commit `2a3941c`, but the PR CI ARM64 artifact
reports `source_commit=2ae0219`, GitHub's synthetic merge commit. It is not an
exact-head deployment artifact. A branch-ref `workflow_dispatch` build with
matching source commit and an independently approved `cameshd` rollback guard
are still required. The old candidate12
rollback guard writes `/usr/sbin/wmeshd`; it cannot guard a separate
`/usr/sbin/cameshd` install. This record does not authorize using that guard
unchanged. Neither router's daemon, service, wireless configuration, bridge,
or RF state was changed during this audit.

| Readback | Root `10.255.255.38` | Relay `10.255.255.39` |
|---|---|---|
| Role / service enabled | root / 1 | relay / 1 |
| Installed `/usr/sbin/wmeshd` SHA-256 | `921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647` | same |
| Existing `/etc/init.d/wmeshd` SHA-256 | `a3f0ce8e57ea63b843c9f94b72d7e7f8a5389354008509550e8b0486c96e35f1` | same |
| Existing `/etc/config/wmesh` SHA-256 | `59e9b2e64d237c167b34d3267c8c6f12ea889db7d8acab631739a7302b25d1c1` | `c35691bb8442673e24993cf094a201d13df31c2f8dac2ae2106518431fe37711` |
| Root AP service / helper SHA-256 | `c8c700962939c961bdaf4a7584865f794e9e6f19a8ee3c5ebf9b0e04357aaf1c` / `b787b8978f3cd4103803c1f980500efc9932d8e5a998f7011ff39e2ede74af90` | absent |
| Overlay available before cleanup | 17,112 KiB | 10,624 KiB |
| Overlay available after archived snapshot relocation | unchanged | **12,764 KiB** |

The committed candidate12 snapshots on both routers contain a **different**
3,604,640-byte daemon (`553ce611a69bcaf72472cdfa7ef6cbe6064d946a5a8c1417e05d0be7b0912a95`).
They are historical records, not a rollback copy of the currently installed
7.4 MiB `wmeshd`. No candidate12 active marker, boot hook, or watcher was
present. The relay snapshot's 13 files match the host archive
`build/overlay-archives-current/relay24_22c49f1.tar.gz` byte for byte; that
archive has SHA-256
`c356440cb56bb377c4c562b76f963527857034573cfb9ee5012eb297d4965fbe`.
After this comparison, the relay snapshot was copied to
`/tmp/wmeshd-candidate12-relay24_22c49f1-relocated-20261129`, verified there,
and removed from overlay. The `/tmp` copy will not survive reboot; the host
archive is the persistent historical copy. Relay overlay free space rose by
2,140 KiB, reflecting UBIFS compression and allocation behavior.

The clean local ARM64 archive from `2a3941cab5be8ae245d576085f66789764621edd`
is `build/cameshd-rollout-2a3941c/cameshd-linux-arm64.tar.gz`, SHA-256
`dbc0e0d7e1077a521d961f62012318ea34c555c187b2c008034bc95acbda27bf`.
It contains `bin/cameshd` of **7,864,480 bytes** (7,681 KiB rounded up),
SHA-256 `f3f8c8558259695211b466b83aafe0ebeb02ab9a500f52fd0180c189cd92e440`.
Its manifest says `source_dirty=false` and
`release_input_sha256=8febef70b67102c1c60168eb96d760b393378b48bca9094da54a00a4ef2c3074`.
Packaged service SHA-256 is
`c2db87cea8fa1d05735f49f9e39509e503e80b78b128781399db0cce4da07a86`;
root AP service and helper are
`7d4537ced29b059ac27c3d1278a229fb372761af2ea0ea95edb2ddf743bca7e4`
and `110f40e56c0d1a3b4a6593950ae48f77e7b801ec955756f0f4a44506435cd6a9`.
At the current relay free-space readback, installing that executable would
leave approximately **5,083 KiB** before UBIFS write overhead and small service
backups. Any later candidate commit requires a fresh build and size check.
Require at least **4,096 KiB free after** staging the exact executable and a
128 KiB allowance for service backups. For `2a3941c`, the read-only package
gate requires 7,681 + 4,096 + 128 = **11,905 KiB** before installation.
With 12,764 KiB currently free, the relay clears that threshold by **859 KiB**;
the final on-device free-space readback must be repeated immediately before
each stage because UBIFS accounting can differ from logical byte counts.
Stage archive and extracted payload under
`/tmp`; stage the executable as `/usr/sbin/cameshd.new.<trial>` on overlay so
the final rename is atomic. Do not retain a duplicate uncompressed binary on
overlay.

## Independent management and recovery limits

Host SSH to both `10.255.255.*` overlay addresses routes through `utun0`.
Both routers have `eth0` carrier and their default route through
`192.168.24.1`, separate from the radio backhaul; their overlay routes use
`wantastic0`. Source-bound overlay pings between routers passed 2/2. A direct
host TCP/22 attempt to their `192.168.24.250/.252` Ethernet addresses over
`utun5` timed out. Thus the available remote SSH route is **not independently
verified** against an overlay or shared-WAN failure. Each router needs its own
detached timer and early-boot rollback; do not rely on the host session to
restore it. Monitor both overlay SSH paths and source-bound radio traffic
throughout the trial. The management route is disjoint from `wmbhsta0` in the
router route table, but this audit did not force a radio outage to prove
management continuity under that fault.

### Overlay service log window

Read-only `/var/log/all.log` inspection used the embedded UTC timestamps,
since each router's local `date` displays CST. In the 18:20–18:24 UTC window,
the relay's `wantasticd` PID 11735 logged **“No newer release available”** at
18:20:42 (`current=offered=v1.0.100+4d53ff7`), an overlay peer route to
`10.255.255.44/32` at 18:22:43, and a peer route to the root
`10.255.255.38/32` at 18:23:58. The root log had no `wantasticd` service,
updater, or route entry matching that window. The root did log repeated
`wmeshd` vendor-IE hostapd acknowledgement errors across 18:22–18:24 UTC;
those entries alone do not establish a mesh outage. The relay log proves
the route addition occurred, but does not establish why it was absent before
or whether an update caused the reported overlay interruption. Preserve
these separate observations in rollout results.

Before each trial, record timestamped `wantasticd` service/updater and
`wantastic0` route events alongside process IDs, overlay SSH, and radio
source-bound traffic. A loss of overlay SSH alone is a management-path
failure and triggers rollback; it is not evidence that the radio data path
failed. Do not start a trial while an updater is changing the overlay service
or its routes. Require a fresh stable 60-second management and radio baseline.

## Required release and guard gates

1. Run the release workflow on the final branch ref and require its ARM64
   `BUILD.txt` to name the exact branch-head commit. The green PR CI run
   `46295656489` built synthetic merge commit `2ae0219` and cannot satisfy
   this gate for `2a3941c`. Require `source_dirty=false`,
   `binary_name=cameshd`, and a matching `binary_sha256` in the branch-ref
   artifact; independently hash the archive and binary. Record the commit,
   archive and binary SHA-256, ELF machine,
   size, and the packaged hashes of the service and root AP helper. A later
   merge commit requires a fresh archive and all-new exact hashes.
2. Implement and VM-test a `cameshd`-specific router-local guard. Snapshot the
   *current* main service and UCI config with hashes. Hash the root AP
   service/helper on root and require those hashes unchanged; this daemon-only
   trial does not install or restart them. Hash and preserve the existing
   `/usr/sbin/wmeshd` **in place**;
   never copy or overwrite that 7.4 MiB executable. Do not use the relocated
   `/tmp` candidate12 snapshot for future rollback: it is older than the live
   daemon and disappears on reboot. A persistent active marker,
   owner token, S14 boot hook (before S98 root AP and S99 daemon), and detached
   monotonic watchdog must be installed and ready before any service or binary
   mutation. Rollback restores exact service/config bytes, removes only its
   owned `/usr/sbin/cameshd`, and restarts the prior `wmeshd` service if it was
   running. A failed restore retains its marker and retries; a boot restore
   must run before either service starts. VM fault tests must kill SSH at each
   mutation stage, reboot at each stage, delay service readiness, and verify
   exact file hashes and no duplicate daemon. Do not reuse the candidate12
   guard without adapting and testing these ownership rules.
3. Fresh preflight on **each** device: boot ID, role, existing daemon/service
   hashes, procd running state, root AP authorization or relay STA association,
   radio source route, overlay route, Ethernet carrier/default route, no active
   guard or other network trial, and overlay space threshold for the **exact**
   package. Refuse any unexpected drift. Keep `/etc/config/network`,
   `/etc/config/wireless`, bridge membership, DHCP and RF settings untouched.
   The new service's default executable path is `/usr/sbin/cameshd`; retain the
   existing `wmeshd` service name so no second procd daemon starts. Existing
   `/etc/config/wmesh` requires no rewrite because it has no `daemon_bin`
   option and the new service defaults to `cameshd`.

The immediate read-only package gate for the current exact branch is:

```sh
git rev-parse HEAD # must be 2a3941cab5be8ae245d576085f66789764621edd
tools/release-build.sh arm64 build/cameshd-rollout-2a3941c
python3 tools/t2-cameshd-rollout-preflight.py \
  build/cameshd-rollout-2a3941c/cameshd-linux-arm64.tar.gz \
  --expected-commit 2a3941cab5be8ae245d576085f66789764621edd \
  --expected-archive-sha256 dbc0e0d7e1077a521d961f62012318ea34c555c187b2c008034bc95acbda27bf \
  --overlay-free-kib 12764 # relay readback; refresh before rollout
```

The local package gate returns nonzero for a dirty/wrong commit, bad ARM64 ELF,
binary hash mismatch, missing service payload, or insufficient space. Its
`overlay-free-kib` input is a readback, not a live measurement; re-read `df -k
/overlay` immediately before each install. Any new commit requires rebuilding
and replacing the expected commit and all recorded hashes. The local archive
above is a sizing and integrity reference; deployment requires the exact-head
branch-ref CI artifact with its own verified hashes. Full CI, including
`go test ./...`, `go vet ./...`, installer rollback labs, and the same-bridge
fault suite, must pass on the exact build commit.

The router-local guard and host driver are implemented under
`tools/t2-cameshd-rollout-guard.sh` and `tools/t2-cameshd-rollout-host.py`.
The [procd rollback fence](cameshd-procd-fence-2026-11-29.md) requires a
stable exact old service command, running PID and `/proc` executable after
rollback; a synthetic out-of-group delayed registration is detected in its
dummy fault lab. This is not yet a target QSDK procd fault result.
Eighteen mock fault tests pass under Linux BusyBox ash, including killed arm,
dead watcher, partial install, failed restart, stale lock, foreign file drift,
and commit/boot cuts. Independent review is still holding live rollout because
a timed-out service wrapper may leave a delayed child after rollback. The host
driver intentionally rejects `--execute` until that concern and exact-head CI
provenance are resolved. The guard's command contract is `preflight`,
`arm <role> <id> 240 <old-binary-sha256>`,
`apply <role> <id> <new-binary-sha256> <new-service-sha256>`, `verify <role> <id>`,
`rollback <role> <id>`, and `commit <role> <id>`. The host orchestrator must
derive the owner token and exact hashes, keep independent SSH monitors open,
and invoke `rollback` on any failed start or probe. A broken host session
must leave the detached timer and S14 hook armed. Until that tool and its
remaining Linux fault tests and independent review pass, **no live
`cameshd` install command is approved by this plan**.

### Procd readback and delayed-action gate (19:13 UTC read-only audit)

Both T2s still expose the prior service through `ubus call service list
'{"name":"wmeshd"}'`: `wmeshd.instances.instance1.running=true`, with root
PID `1632` and relay PID `3946`, `command[0]=/usr/sbin/wmeshd` and a 5-second
respawn timeout. `/proc/<pid>/exe` matches the old executable on each node.
Use `jsonfilter` on the live JSON to read only `running`, `pid` and
`command[0]`, then verify that exact PID's executable and unique daemon count.
The existing `/etc/init.d/wmeshd status` returned zero but printed only the
`rc.common` syntax on relay; its return code alone is **not** a process proof.

The packaged service has `USE_PROCD=1`. On these QSDK images,
`_procd_close_instance` only closes JSON; `_procd_close_service` sends a
foreground `ubus call service set`. The target `/etc/rc.common` restart path
first sends `service delete` via `procd_kill` and then sends `service set`.
The RPC call waits for its reply, while the actual daemon start and respawn
remain procd's separate work. The new
`cameshd-guard-exec` isolates its direct restart shell tree with a Linux
session/process group, but this cannot cancel an out-of-group procd action.
An independent local negative control (`tools/test_cameshd_guard_external_child.py`)
launches a child that calls `setsid` before the service script returns: the
current helper reports success and that child still runs later. Run that
test with `--enforce` as a rollout gate; it currently fails. This does not
prove an actual procd race on the routers, but it invalidates a claim that
process-group cancellation alone covers every late daemon action.

Before removing the live-execution block, qualify a procd fence on the **same
firmware**. On rollback, cancel the owned restart group, restore the old
service and remove or make the owned `cameshd` path non-executable before any
old-service registration, then clear the candidate procd instance and
register the old service under the exact prior command. Read back procd's
instance command, running PID, `/proc/<pid>/exe`, unique process count, and
absence of `cameshd` repeatedly across a declared quiet window covering at
least two 5-second respawn intervals. Keep the local timer and boot marker
armed until those readbacks pass. Inject a delayed candidate service
registration after the initial old-service readback in a firmware-equivalent
fault test; the guard must detect or prevent it and restore the old service
again. A finite quiet window without that injected fault is not proof that
an in-flight procd request cannot arrive later. Only a demonstrated ordering
or executable fence plus this fault test can close the no-late-action gate.

## Sequential rollout

1. **Relay first.** Stage archive in relay `/tmp`, verify hashes, install the
   local guard and boot hook, and confirm the detached timer is ready. Use a
   240-second maximum trial. Stage the verified executable on overlay and
   atomically rename to `/usr/sbin/cameshd`; atomically replace the service
   script. Restart `/etc/init.d/wmeshd` only. Never run `ifdown`, `ifup`,
   `network reload`, `wifi`, a bridge command, or a root AP restart. Before
   expiry, verify the process executable inode is `/usr/sbin/cameshd`, its
   SHA-256 is exact, and root/relay control and radio association persist.
   Run simultaneous 100 ms source-bound ICMP probes in both directions for
   60 seconds (600 packets each); require valid timing, no scheduler misses,
   exact endpoints/boot IDs, and zero loss. Check overlay SSH and Ethernet
   route during the probes. On any start failure, hash drift, probe loss,
   association change, or management failure, invoke the relay guard's
   `rollback` immediately if SSH remains; if SSH is lost, let its detached
   watchdog or boot hook restore locally. After rollback, require the old
   `wmeshd` executable SHA, service/config SHA, old process executable path,
   radio association, and overlay SSH to match fresh preflight before another
   attempt. Explicitly commit this relay guard only after matching readbacks.
2. **Root second.** Recheck the relay after its guard has committed. Arm an
   independent root timer and S14 boot hook, stage/install the same binary and
   packaged main service file, and restart only the root
   `/etc/init.d/wmeshd` daemon. Keep the already running root AP supervisors
   and hostapd processes untouched during this no-RF-change rollout. Repeat
   exact process/hash, association, overlay, route, and 600-packet bidirectional
   probes. Commit root only after passing. If root rolls back, the committed
   new relay must still interoperate with the old root; test that mixed-version
   path before reattempting. The new root AP helper is packaged but its
   post-reboot runtime path remains a separate qualification gate because this
   rollout deliberately does not install or restart the AP helper.
3. After both commits, verify both overlay SSH sessions, exact deployed hashes,
   no active guard markers, no second `cameshd`/`wmeshd` process, root AP
   authorization, relay STA association, and 100 ms traffic. Record actual
   probe JSON and post-cleanup readbacks. Publish or label a stable release
   only from the exact integrated commit and after the remaining hardware
   feature acceptance gates have been met; a daemon rename is not evidence of
   MLO, roaming, wired failover, or client throughput.

Rollback can also be selected after a committed install by setting
`wmesh.global.daemon_bin=/usr/sbin/wmeshd` and restarting the existing service;
the packaged root AP service passes the same selection to its helper. This
operator rollback does not replace a timer and boot guard during the trial.

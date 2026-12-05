# Matched-service binaries: inert T2 staging plan

Status: **source-only; live staging NO-GO.** This describes one reversible copy
of reviewed binaries to tmpfs on root .38 and relay .51. It does not arm a
guard, register a procd service, execute either binary, alter a route, bridge,
firewall or radio, or authorize the A/B/C pilot. Wait for the matched-service
guard VM admission and separate reviewer approval before any device contact.

## Immutable inputs

Use only the retained binaries in
`docs/validation/evidence/t2-matched-service-static-arm64-2026-12-05/binaries/`:

| File | SHA256 | Destination |
| --- | --- | --- |
| `t2-matched-service-udp` | `ebbd495c67080febbd9e56ff071dc2068165dd6060b02f29a72f19326206069b` | .38 and .51 |
| `t2-matched-service-icmp-rtt` | `f10863d0e3d9abd24e4124c3fc59328aec795627d0c582f6294a562b624c8f3b` | .38 only |

Before transfer, check local file type (regular, not symlink), SHA256 and
read-only evidence manifest. The binaries are static ARM64 glibc builds, not
QSDK SDK builds. Their official OpenWrt VM result is an ABI smoke, not T2
admission.

Use the dedicated known-hosts file pinned at SHA256
`86f49f1e26e9984368ed0963a710b9745e17768c508dbf78b5e48954a287bdf6`.
Check its exact root and relay host-key fingerprints using the existing
`tools/t2-dualflow-readback-host.py` implementation (SHA256
`29c9adfa6ac0f122eaaa99351c71e9d31909a8244da671852ad3c584bb409075`):
root `SHA256:1VLm+J6L3xcpGnKTfmEAIaA3ZdfgBxrhRNGThyiLewY`, relay
`SHA256:iUk8JfQ7CdDjKrRxN4oqiWTQnhl7lumgMlqyiVTlguM`. Use the scoped
lab RSA key locally without printing/copying it; no agent forwarding,
connection multiplexing or host-key update. Root SSH is direct to
`10.255.255.38:22001`; relay SSH uses the pinned root ProxyCommand to
`192.168.24.245:22001` over .51 eth5, with the pinned .51 HostKeyAlias.
Bound each SSH call and its full process group; cap saved stdout/stderr.

Before any executable staging script is reviewed, pin the approved baseline:
`docs/validation/evidence/t2-dualflow-readback-candidate-2026-12-05/candidate-baseline.json`
SHA256 `411bfb25492b1204d1fa6fd41a88e22d356055b84837a8960e72e68992133a55`,
its evidence `SHA256SUMS` SHA256
`6c3693737b8053443083b109b295ef12710669193dbdb38578eca52533235ca4`,
and the successful second verification
`docs/validation/evidence/t2-dualflow-readback-verify2-2026-12-05/SHA256SUMS`
SHA256 `9ad3a5c7331d2f3633693b6f8b064ee01b1bef989281fe852d03772aa89212e4`
(`verify=complete`). Verify each manifest before using its contents.
These retained receipts are comparison inputs, not proof of current boot or
health; a changed boot or tuple requires a newly reviewed baseline.

## Read-only admission

Record host time, both boot IDs and the approved readback baseline. Independently
prove root eth0 WAN, root 6 GHz AP, root→.39 primary control, root→.51 eth5
ping and fresh key-auth SSH with `SSH_CONNECTION` ending at .51 eth5.
On .51 require 6 GHz metric 100, 5 GHz metric 300 and eth5 metric 500 as
currently approved, with the selected route still metric 100. Check all
relevant root and relay ifindices, addresses, route tables/rules, firewall
OUTPUT/INPUT, interface flags/offloads and bridge masters against the approved
baseline. Check .39 primary/management health through the independent root
monitor. On **both** T2s, capture `/proc/self/mountinfo` and require an
exact `/tmp` mount with filesystem type `tmpfs`; reject a missing, bind,
overlay or unreadable mount record. Inventory `ip netns list`, matching
`/var/run/netns` entries, relevant `/tmp/run` owner receipts, procd
instances, matched-service processes and all previous matched-service stage
paths. Preserve this inventory in evidence. An unexpected namespace, live
matched-service owner or receipt aborts this first harness. All retained
matched-service history, including stopped guard directories, must be absent;
if present, obtain a separately reviewed admission design. Never clear history
to make admission pass. Any unknown value,
timeout or differing boot ID aborts before copy.

## Inert transaction

1. Generate a 96-bit random transaction ID on the host. On each device,
   derive the one exact path `/tmp/wmesh-matched-inert.<txid>.<role>` and
   create it with exclusive `mkdir` and `umask 077`; require a non-symlink
   directory owned by UID 0, mode 0700,
   without symlink components and still under the verified `/tmp` tmpfs.
   Record its exact path, role, boot ID and transaction ID in a
   root-owned mode-0600 `.owner` receipt with hardlink count exactly 1.
   Never reuse an old stage directory.
2. Over the pinned SSH path, stream only the role's listed binaries into
   exact absent filenames in that private directory with no-clobber semantics.
   Keep both files mode 0600, UID 0 and hardlink count exactly 1, so neither
   can be executed or alias another file. Reject symlinks for the receipt,
   binaries and any recorded partial-transfer temp file. A partial transfer
   or SSH failure remains an owned partial stage for checked cleanup.
   Do not install init scripts, change UCI, chmod executable, or call
   `clock`/any helper subcommand.
3. Read back both boot IDs; require unchanged. Check `.owner` exact content,
   stage UID/mode 0:700, each staged regular file UID/mode/links 0:600:1
   and no symlink, exact SHA256, and no extra entries. Check `.owner` as a
   regular UID/mode/links 0:600:1 file. Save raw checked receipts and
   a host-side SHA256SUMS. Confirm no new procd instance, process, route,
   rule, bridge or interface change. Repeat the independent root WAN/.39 and
   .51 wired/6 GHz/5 GHz health checks. A successful inert stage reports only
   `staged_inert`, never `ready`.

## Cleanup and fault cases

Cleanup is mandatory on success and failure unless a subsequent reviewed
transaction explicitly adopts the exact stage. Recheck each device's boot ID,
stage path, `/tmp` tmpfs, no-symlink components, UID/mode/link counts, and
`.owner` receipt first. Compare the namespace/receipt/process inventory to
the pre-stage snapshot; do not touch or retire unrelated historical state.
Remove only the role's known regular binary filenames (root UDP and RTT;
relay UDP) and any
recorded partial-transfer temp file, then the exact `.owner` file; require
the directory empty and `rmdir` it. If boot changed, report inconclusive and
verify tmpfs absence on the new boot by a separate read-only check. If ownership or type is
ambiguous, quarantine the path and request independent wired rescue; never
delete a foreign file. Verify stage path absent with both `! -e` and
`! -L`, no stage child/service, and a post-cleanup baseline/management
readback on .38, .51 and .39. Save the unchanged historical inventory and
new exact-stage absence as separate receipts.

Save timestamped preflight, stage, post-stage and cleanup outputs, exact exit
codes, boot IDs, digest receipts, and a manifest. Bounded host cleanup must
continue over the independent wired .51 path if a radio path fails; no broad
`rm -rf` or service restart is part of this transaction. A failed cleanup
leaves the result `inconclusive` and the stage quarantined for exact review.
The host harness has no device-local watchdog because it does not execute the
binaries or mutate network state. On a lost create reply it checks and retires
only the deterministic path with the exact owner receipt. A crash between
`mkdir` and `.owner` creation, or host SIGKILL, can still leave an inert
directory; an unowned/unknown path remains quarantined for separate review.

## Source-only host harness

`tools/t2-matched-service-inert-stage-host.py` accepts `--mode preflight-only`
or `--mode stage-and-retire` plus explicit `--key`, `--known-hosts`, `--helper`,
`--readback-shell`, `--baseline-dir`, `--verify-dir`, `--artifact-dir`, and a
new `--out` evidence directory. It uses the pinned readback helper's bounded
SSH process-group transport and requires empty matched-service history.
`stage-and-retire` is **not authorized for T2 execution** until independent
source review and fresh device gates pass. Current source qualification is
synthetic only.

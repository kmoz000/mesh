# RTT pre-open integration contract (source-only, 2026-12-06)

Status: **design only; LIVE_ADMISSION and GROUPED_LIVE_ADMISSION remain false.** No build, hosted test, staging, or T2 operation follows from this note. The standalone publisher's normal and same-boot fault receipts prove only its isolated state-file behavior. The proposed integration must pass separate guard, helper, host, and QSDK gates.

## Isolated source prototype (not yet runnable or reviewed)

The separate worktree adds a VM-only native lock-fd initializer/guard exec
wrapper, changes the root init command and shell guard to use its inherited fd9,
and adds `publish.done` after the publisher's target directory fsync, temp
unlink, second directory fsync and target nlink1 check. A VM-only RTT control
helper opens and verifies both raw sockets, writes `socket.ready`, refuses an
uncommitted target, and writes `child.rtt.target.ready` after the same lock and
owner checks. It contains **no send or receive call** and therefore cannot
qualify RTT timing, echo matching, or loaded traffic. The guard starts this
control child before target publication and requires the durable completion
receipt before admitting UDP. The host source now orders root socket readiness
before relay arm and uses the lock-fd wrapper for root actions. The new native
binary SHA pins are intentionally empty until a reviewed hosted build; the
production RTT send path remains unchanged, so this prototype cannot run as a
matched pilot.

All newly staged native actors require the disposable-QEMU sentinel and reject
T2 interface names. The host live flags remain false. Before any hosted VM
workflow, source audit must resolve nested fd9 lifetime, procd command identity,
exact shell/native lock inode matching, owner races, and stage binary pins.
The source host also lacks a proven recovery path for a lost preopen receipt;
the current behavior is fail-closed and consumes the trial.

The first disposable fixture stages the three native VM actors against a
synthetic root state and private `t2br`. It covers normal completion, a visible
target without `publish.done`, stop under the shared lock after link but before
done, lock replacement, stop before publication, transaction owner death and
preopen timeout. `withheld-readback` withholds host progress after socket-ready;
it is a **local surrogate**, not an actual SSH caller-loss test. `delayed-handoff`
inserts and records a four-second guest pause before prepare; it is not a
measured two-device SSH timing test. These cases do not use procd or run the
production RTT sender. A second fresh-guest fixture must exercise the actual
guard/procd and host transport before any lifecycle qualification.
The fixture emits its success marker only after exact child, transaction and
watcher PID/start terminal receipts, private bridge removal and baseline
address/route equality. The workflow retrieves the guest directory before
checking the fixture rc or marker, rejects nonregular paths, generates a
SHA256SUMS manifest for every retrieved regular file and verifies it in place.

## Source baseline and current mismatch

The disposable grouped guard used for this design is `tools/t2-matched-service-guard-v1.sh` SHA `8e372ae797e38a3722c87c24d51e7686b10a4e41262f895eeefd26423c71edc9`; the isolated grouped host is SHA `426afd92c7fdd30979c247f10c49ca59cdf81a56c650fda3ebd9c8ac0941fd82`. The production RTT source is `tools/t2-matched-service-icmp-rtt.c` SHA `630de0c4668a54a07030f78fe9545c1481478fe05019734d2e9e2d0d8421f1ea`. The standalone native publisher is SHA `287a90590dbe60979af5426c135a12848205ae8c90bf824ca3be21892302ea50`. These are not one tested integrated pin set. The main workspace guard/host differ from the isolated grouped baseline, so no file copy or hash substitution is implied.

Today the grouped guard's `child_launch rtt` requires `launch.target` and forks the RTT helper only after publication. Its `lock_take` uses `exec 9> "$state/tx.lock"`, which can create/truncate or follow a replaced path; `arm` does not pin that inode. `launch` writes the target through shell redirection. The RTT helper takes its target on argv, opens raw sockets, then prints the ready header. This order produced a live exact child with a zero-byte CSV at target−11.018s in disposable QEMU even with an immediate-header native mock. It cannot be made admissible by treating a late header as ready.

## Owned state and exact receipts

The root stage remains `/tmp/wmesh-matched-service-v1-root-NONCE32`; the state remains `/tmp/run/wmesh-matched-service-v1-root-NONCE32`. Every authority-bearing file is an exact root-owned regular file with mode0600 and nlink1, read through a pinned root0700 non-symlink state directory fd. Receipt lines include a final newline and have no extra fields. The publisher's linked target must have nlink1 after its temp is removed; a post-link failure may leave target and temp at nlink2 and is **unknown**, never a successful commit.

| File | Exact line / purpose |
| --- | --- |
| `tx.lock.identity` | `BOOT NONCE DEV INO` for the exclusive lock inode created once at arm |
| `transact.owner` | `BOOT NONCE root PID START` for the live grouped transaction |
| `watch.ready` and generation ledger | `BOOT NONCE PID START` plus the existing exact ledger history |
| `child.rtt.owner`, `child.rtt.approved` | `BOOT NONCE PID START`, identical bytes |
| `socket.ready` | `BOOT NONCE PID START IFINDEX`, written by the pre-opened child only after both raw sockets are bound and verified |
| `launch.prepare` | `BOOT NONCE root PREPARED_NS EXPIRY_NS`, expiry=prepared+6s |
| `launch.approved` | `BOOT NONCE`, written once by guarded commit admission |
| `publish.intent` | `BOOT NONCE root`, consumed on any partial or unknown publication |
| `launch.target` | `BOOT NONCE ARM IFINDEX TARGET_NS`, published once by no-clobber link; visibility alone grants no permission |
| `publish.done` | `BOOT NONCE TARGET_DEV TARGET_INO TARGET_NS`, written once after target directory fsync, exact temp unlink and second directory fsync; root0600/nlink1 and fsynced itself and the directory |
| `child.rtt.target.ready` | `BOOT NONCE PID START IFINDEX TARGET_NS`, written by the same child after full target admission and before any send |
| `launch.ready` | `BOOT NONCE TARGET_NS`, written only after exact RTT target-ready and UDP ready checks |

The CSV's socket-ready and target-ready comment lines are diagnostic mirrors of the owned receipts. An empty or blocked CSV cannot itself authorize target publication or a send. The host archives raw receipts, `/proc/PID/stat`, procd JSON, target/temp inode and hashes, both child exit statuses, and the watcher ledger; a summary line alone is insufficient.

## Lock and transition order

1. At root arm, a native initializer must create `tx.lock` with `openat(O_CREAT|O_EXCL|O_NOFOLLOW,0600)`, fsync it and the state directory, and pin its device/inode in `tx.lock.identity`. Every guard action, native publisher, and RTT send path must open that same inode with `O_NOFOLLOW`, check root0600/nlink1 and state-dir identity, acquire `flock`, then recheck pathname/inode and boot/nonce before state mutation. The current shell `exec 9>` is **not** an acceptable production lock acquisition. A native fd-provisioning wrapper for guard actions or equivalent native actor is required; its exact fd lifetime and nested calls need a disposable fault test before implementation is accepted. A root process that can replace the lock path between final recheck and mutation remains a residual race unless all mutation is confined to one actor holding the pinned directory fd; do not claim protection from arbitrary concurrent root writes.
2. Root `transact` commits its exact owner under the lock, then starts **one** RTT child via per-child `launch.rtt.intent`, exact child-owned PID/start receipt, and parent approval. No target exists. The new RTT `probe_prepare` mode checks stage/state dev:ino, boot/nonce/arm/ifindex, watcher generation and transaction owner; it opens/binds/readbacks both raw ICMP sockets, writes `socket.ready` exclusively and fsyncs it, then waits for target under an independent bounded precommit deadline. It never sends or creates `child.rtt.target.ready` before a valid target. A missing owner after fork remains quarantined. A stop before target drains the exact known child or retains quarantine on unknown identity; it cannot be reported as a positive terminal arm.
3. Host starts root arm and root grouped transaction first and obtains one read-only exact socket-ready proof. Only then does it arm relay RX and start the relay grouped transaction. Let `R` be the host monotonic time immediately before the relay arm request and `P` the host time when root prepare reply is received. Before commit, require `R + 45s >= P + 6s lease + 15s maximum target lead + 10s load + 2s safety`. Require relay exact RX-ready observation before `P`, so its actual start precedes the target. This uses host request/reply brackets and elapsed durations, never subtraction of root and relay clock origins. Root guardian remaining must still be ≥70s at prepare and again at publication. A slow pre-open or SSH result abstains; it does not extend either lease or replay the nonce. Health BAD issues an exact owned stop, and unknown SSH reply is read-only reconciliation.
4. Root commit checks live exact transaction/watch/RTT child, socket-ready receipt, relay coverage admission, no stop/quarantine/freeze, approval lease and guardian margin under the pinned lock. It uses the native publisher once. After durable temp write/fsync it repeats exact identity, stop, expiry and margin checks immediately before `linkat`; it retains `publish.intent` on every outcome. After `linkat`, the publisher fsyncs the directory, unlinks only its exact temp, fsyncs the directory again, proves target root0600/nlink1 and unchanged dev:ino/bytes, then creates and fsyncs canonical `publish.done` and the directory under the same lock. Only `publish.done` makes a target **committed**. Stop writes `stop.request` under the same lock. Thus stop-first leaves no target, while link-first with a failure before done leaves a visible but **uncommitted** target and no traffic. A failed or lost publisher result consumes the nonce even if `launch.target` exists; no retry is permitted.
5. The pre-opened RTT child takes the same pinned lock before target admission. It requires `publish.done` to be durable and canonical, no stop/quarantine/freeze, target root0600/nlink1 with the receipt's dev:ino, complete canonical target bytes, pinned target fd/path identity, exact live transaction/watch/child, and the existing 10.25–15s lead. A visible target without done, a done with missing temp-unlink proof, or a target at nlink2 gives **zero sends** and waits only within the precommit bound or exits nonzero. After acceptance it writes and fsyncs `child.rtt.target.ready`. It computes a new post-target hard runtime; the old 40s limit measured from process start is unsuitable across pre-open. Each of 600 echo epochs takes the same pinned lock, checks stop/freeze/quarantine, exact identities and deadline, calls nonblocking `sendto` while still holding the lock, and releases it. This forbids a new send after a committed stop; a send already in the kernel at stop request is bounded in flight. Any unreadable `/proc`, D/X/Z state, lock swap or target mutation is a nonzero exit and no permission to send.
6. Guard watcher waits for `publish.done`, not mere `launch.target` visibility, before considering a UDP launch. Guard waits for exact `child.rtt.target.ready` and target-ready CSV header while target−now>10.1s, then launches UDP under its existing target−9s gate. Root `launch.ready` and host `committed` receipts bind the same target and `publish.done`. After commit, the host brackets one root monotonic clock read: request `C0`, reply `C1`, returned root clock `C`, target receipt `T`. With `T−C` an elapsed duration, require the actual lower-bound relay end `R+45s` to exceed `C1+(T−C)+10s load+2s safety`; also require relay ready observation before the earliest possible target. This postcommit check verifies actual coverage and cannot replace the precommit admission bound because traffic may already have begun. Positive containment requires both exact child exits/status0, the complete watcher ledger and frozen service contract, no quarantine, and postflight network equality. A pretarget stop or unknown publication is inconclusive safety evidence, never positive pilot completion.

## Fault gates before any hosted or target qualification

Use fresh QEMU guests for each consumed nonce. Capture original and later watcher generations, exact child owner/proc/exit, raw target/lock inode and service JSON before terminal classification.

- **No pretarget send:** prepare child and hold absent target beyond several echo epochs; raw socket capture stays empty. Commit once, admit exact target-ready, then prove the first send is at target−10s and all later sends obey the 50ms schedule. A native mock can prove control ordering; the real RTT binary must separately prove raw socket behavior.
- **Stop and health races:** stop before child owner, after socket-ready, during publisher temp fsync, just before link, after link but before target-ready, and during one send. Stop-first must leave target absent; link-first must stop the child before a later send. Unknown identity quarantines and preserves stage. Exercise SSH caller loss at every phase without replay.
- **Visible target without completion:** inject the reviewed post-link failure after `linkat` but before directory fsync, and separate failures after first dir fsync, after temp unlink, and before `publish.done` fsync. The raw target may exist, but `publish.done` is absent or invalid, RTT sends remain zero, and no UDP intent/positive terminal marker may appear. A complete `publish.done` with changed target inode/bytes, nlink2 or broken symlink is also refused.
- **Ownership and namespace:** watcher death/respawn, transaction death, late child receipt, malformed or broken-symlink `socket.ready`/target/lock, lock inode replacement before and during send, state-dir replacement, boot change, PID reuse, and foreign procd replacement. No changed identity can grant permission or be marked terminal.
- **Time bounds:** measure root pre-open through relay arm, prepare, target publication and target-ready on realistic 2–3.6s SSH. A provisional 22–25s precommit child bound is only a safe timeout; it must also leave ≥70s root guardian margin and ≥10s relay RX coverage. Inject blocked stdout, SIGSTOP, stalled fsync and unreadable `/proc`; every failed gate must consume the nonce or quarantine it without traffic.

The first source gate is the pinned native lock-fd interface and an owned `probe_prepare` state machine with zero pretarget sends. Until those are reviewed together, the standalone publisher must not be wired into the grouped guard or host, and all live flags remain false.

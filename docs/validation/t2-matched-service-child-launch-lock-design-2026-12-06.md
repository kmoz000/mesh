# Loaded child launch lock contention: source-only design

The disposable RTT trace in run 47652087344 has 61 no-send late skips that
never acquired `tx.lock`. They occur in bursts at epochs 45–91, 94–98 and
141–149. The first archive retained only the first 256 bytes of the watcher
bracket. Run 47653230415 archived the full 400-byte bracket with exact live
watcher PID 3678/start 5316: lock acquired at 76.800 s, target read at
77.040 s, preopen ready at 77.670 s, intent committed at 77.890 s, child
approved at 79.210 s, and lock released at 79.320 s. The measured hold was
2.520 s; the intent-to-approval wait occupied 1.320 s of it. The run's RTT
no-lock skips in epochs 51–98 fall inside this interval. Earlier skips and
later bursts still need independent holder attribution. The run failed the
unchanged noncontiguous `capture_sequence` gate; intentional STOP, exact
child/transaction/watcher terminal checks, service absence, and network
cleanup passed. It is a lock-hold diagnosis, not cadence qualification.

The current guard keeps `tx.lock` while it writes the immutable intent,
forks the child, waits up to three one-second polls for `child.0.owner`, and
writes the exact approval. This protects stop/launch ordering but can block
20pps RTT authority for more than one physical-send cutoff. The VM fixture
must archive the full, root-owned 2 KiB bracket with the same watcher
PID/start and ordered acquisition, intent, approval and release timestamps.

The pinned production UDP TX source (`t2-matched-service-udp.c` in the
matched ARM release) accepts target lead only from 250 ms through 10 s.
RTT's first planned idle echo is target−10 s. Moving UDP `exec` far enough
before that first RTT epoch is outside the current UDP ABI. The fixture's
header-only UDP mock now checks the same 250 ms–10 s lead; it still opens no
socket and sends no payload. An early-launch experiment would require a new
reviewed UDP binary, host pin, and no-early-send/STOP faults before it could
qualify any loaded operation.

## Candidate two-phase launch, not yet implemented

1. Under the same immutable `tx.lock`, recheck watcher/transaction, STOP,
   quarantine, deadline, namespace and helper arguments. Commit exactly one
   per-band intent, fork a child that cannot exec before an exact approval,
   then release the lock. If the parent cannot establish that a fork occurred,
   quarantine; never classify an intent without owner as terminal.
2. Wait outside the lock for the child's canonical boot/nonce/PID/start owner
   receipt, with the existing bounded timeout. STOP may acquire the lock
   during this wait. A missing, malformed, symlinked or late owner leaves the
   intent quarantined; `stop_children` drains any exact known child and never
   writes `stopped` while the owner remains unresolved.
3. Reacquire the pinned lock. Require the same immutable intent, exact live
   child PID/start equal to the fork result, unchanged watcher/transaction
   generation and image, active state, no STOP/freeze/stopped/quarantine, and
   remaining guardian/target margin. Commit the canonical one-shot approval
   while holding the lock. If STOP won, refuse approval and take the expected
   stop/drain path. If approval won, STOP serializes after it and drains the
   exact child.
4. The child must verify its own PID/start, approval, stop/deadline and target
   immediately before exec. The present shell check followed by `exec` is
   insufficient: STOP can commit between them. A candidate UDP helper must
   close or reject any inherited watcher lock descriptor and independently
   open `tx.lock` relative to the pinned state directory with no-follow,
   nonblocking and close-on-exec flags. It must fstat the new descriptor as
   root-owned regular mode 0600, nlink 1, and the exact dev:ino in the
   immutable arm lock identity; recheck the path identity before authority.
   This separately opened descriptor must have a distinct open file
   description from watcher/STOP. A dup or inherited FD is unsafe: Linux
   `flock` locks associate with the open file description, so a child using
   the same description can appear to acquire an already-held lock and its
   unlock can release the watcher's lock. Under its own lock, the helper
   repeats exact STOP, boot/nonce, child and watcher generation,
   target/guardian and deadline checks before any packet. It holds its own
   lock through each nonblocking send syscall, then releases it. If STOP
   wins before helper admission, no send occurs; if a send wins, STOP waits
   for its bounded syscall and then prevents every later send. The current
   production UDP helper has no shared-lock send authority, so the
   check-to-exec gap remains a live blocker even if watcher lock hold is
   shortened.

The two-phase transition itself must not classify the child as safe merely
because the parent saw a receipt. A fork with no canonical owner is retained
as an unresolved intent and quarantine, while known exact children are
drained. The post-wait lock acquisition must use a bounded wait that cannot
extend the guardian or target admission window. A failed reacquisition or
identity check writes no approval and enters the same expected-stop or
quarantine path. The stage and tombstone remain for same-boot no-replay.

Fresh-guest faults must pause after fork/before owner, after owner/before
approval, and after approval/before exec; make STOP win and approval win in
separate runs. Also test STOP at helper admission and at the send boundary,
SIGKILL watcher in each gap, malformed/missing/late owner, same-name procd
respawn, caller loss, lock inode replacement, and deadline expiry. Record
exact fork PID/start, intent and approval bytes, lock acquisition/release,
STOP commit, helper admission and packet capture so the ordering is
independently checkable. Each run must prove no replay, no false
`stopped`/`disarmed`, exact known PID/start terminal, service generation and
network restoration. Keep the 47.5 ms RTT gap, both full guard scans,
physical cutoff and loaded live admission unchanged while this protocol is
reviewed.

## UDP per-send cost gate

The 5 Mb/s A schedule has 5,197 UDP epochs in 10 s, spaced 1,924,187 ns.
The measured RTT VM authority path takes about 8.9 ms from start to final
cutoff, including about 2.34 ms for two full guard-file scans. Copying that
full path onto every UDP packet cannot establish 5 Mb/s schedule fidelity in
the disposable VM. The independent UDP lock primitive is only a source
building block; it is not wired to the helper and does not authorize sends.

A later candidate must establish an immutable boot/nonce/arm, state inode,
guard image, transaction/watch/child generation and target binding before
the first send, then define the smallest fresh checks that still prove those
same identities under its independent lock for **each** send. At minimum,
each critical section must check the exact lock inode/path, STOP/freeze and
quarantine absence, active state, exact owner liveness/generation, guardian
deadline and physical-send cutoff immediately before nonblocking `sendto`.
Any cached fact needs a separate proof that no actor can replace it while
traffic is allowed. The kernel and installed QSDK capabilities needed for a
faster immutable binding are unproven; this proposal remains a blocker, not
permission to omit identity checks. Instrument per-send lock wait, identity,
STOP/deadline, and syscall timestamps in a disposable guest. A candidate
must pass the reviewed 1.924 ms packet schedule and STOP faults before any
loaded target pilot.

For the next fast-path experiment, budget the distinct-OFD lock, a fresh
canonical STOP/transaction-generation marker check, guardian/epoch cutoff,
and nonblocking send as one critical section. Measure average below 100 µs,
p99 below 250 µs, and worst below 1 ms on the intended hardware before
admitting the 1.924 ms schedule. These are proposed admission budgets, not
measured results. STOP must commit its marker under the same lock and receive
a separate no-more-send acknowledgment after the helper has left any send
critical section. The safety claim is no `sendto` syscall after that ACK;
packets already queued by the kernel may egress later. Any stale image,
generation or path must fail closed, and the fast binding needs independent
proof against replacement and reboot before omitting full file scans from
each packet.

Before any integrated send test, a fresh guest must prove that helper and
watcher/STOP have independent open file descriptions: while the watcher
holds its pinned FD9 lock, the separately opened helper descriptor cannot
acquire it; its unlock cannot release the watcher lock; and STOP cannot pass
a helper-held send critical section until the bounded send returns. Include
lock path replacement and symlink faults, fork/exec descriptor leak checks,
and a STOP between shell check and helper admission. Capture exact fdinfo,
dev:ino and ordered monotonic receipts. A failure is abstention, never
traffic authorization.

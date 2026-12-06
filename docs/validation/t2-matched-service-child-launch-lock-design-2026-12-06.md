# Loaded child launch lock contention: source-only design

The disposable RTT trace in run 47652087344 has 61 no-send late skips that
never acquired `tx.lock`. They occur in bursts at epochs 45–91, 94–98 and
141–149. The first burst overlaps the root watcher entering `child_launch 0`:
its VM bracket records lock acquisition at 78.770 s and the preopen-ready
check at 79.630 s. The failure archive retained only the first 256 bytes of
that bracket, so it does not prove the exact lock release or all holders.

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
   immediately before exec. A check-to-exec race against STOP remains a
   separate safety proof: the UDP helper currently has no shared-lock
   admission at its first send. This design does not authorize a live arm
   until that gap is bounded or closed.

Fresh-guest faults must pause after fork/before owner, after owner/before
approval, and after approval/before exec; make STOP win and approval win in
separate runs; SIGKILL watcher in each gap; inject malformed/missing owner,
same-name procd respawn, caller loss and deadline expiry. Each run must prove
no replay, no false `stopped`/`disarmed`, exact known PID/start terminal,
service generation and network restoration. Keep the 47.5 ms RTT gap, both
full guard scans, physical cutoff and loaded live admission unchanged while
this protocol is reviewed.

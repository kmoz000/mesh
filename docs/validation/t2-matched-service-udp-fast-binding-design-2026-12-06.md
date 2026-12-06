# UDP fast authority binding: source-only feasibility gate

Status: design only. No UDP helper is wired to the independent lock primitive;
loaded admission remains false. No build, hosted run or T2 action follows from
this note. The source-only primitive is `tools/t2-matched-udp-independent-lock-proto.h`
at commit `9f0366a0`; it cannot send packets.

## Pinned constraints

The preregistered 5 Mb/s A arm schedules 5,197 UDP packets in 10 s at
1,924,187 ns intervals. The production UDP TX ABI accepts a target only
250 ms–10 s ahead. RTT begins at target−10 s. A disposable RTT trace measured
about 8.9 ms from authority entry to final send cutoff, including 2.34 ms
for two full guard-byte comparisons. Copying that path into every UDP packet
would miss the 1.924 ms schedule on the tested VM. Moving UDP exec before
target−10 s violates the production UDP lead bound.

The installed T2 kernel is QSDK Linux 5.4.213; the disposable OpenWrt VM is
Linux 6.6.110. Mainline Linux 5.4 has `pidfd_open` in principle, but this
vendor image's syscall/configuration and libc wrapper are unproven. Likewise
`memfd_create` sealing must be tested on the installed image before use.
Kernel-version inference is not an ABI result. The current source-only
primitive uses a separately opened `flock` file description; this is
necessary because a dup/inherited watcher FD can share and release its lock.

## Proposed binding and STOP contract

1. Under the exact state `tx.lock`, establish the boot, trial, arm, target,
   state-directory and lock dev:ino, root-owned code bytes/inode, one-shot
   intent/approval, child PID/start/image, transaction PID/start/image and
   watcher PID/start/image. A native initializer must produce an immutable
   authority capsule covering those bytes and generations. A sealed memfd
   is one candidate, **conditional on QSDK capability and exact seal readback**;
   a sealed copy does not freeze the original guard/helper bytes. An ordinary
   tmpfs file with cached bytes is not immutable against in-place root writes.
   The helper must prove its own executable inode and
   independently open the exact lock. It must reject inherited aliases.
2. Before every UDP `sendto`, acquire the helper's distinct OFD lock. Under
   it, recheck the same lock and state path identity, active/no quarantine,
   STOP/freeze marker absence, exact transaction/watch/child generation and
   liveness, boot/guardian deadline, target schedule and fresh physical-send
   cutoff. Hold the lock through a nonblocking syscall, then release it.
   Unsupported or unreadable identity fails closed. A cached capsule cannot
   substitute for the fresh dynamic checks.
3. STOP commits its durable marker under that same lock. It then waits for
   exact helper exit or a separate no-more-send acknowledgment after the
   helper has left its last critical section. The claim is **no later
   `sendto` syscall after ACK**. Packets queued before ACK may still emerge
   from the kernel. A failed unlock poisons the helper and requires terminal
   quarantine; no next packet or replay is allowed.

### Replacement and race model

The reviewed guard already rejects symlink, wrong-owner, wrong-mode and
wrong-inode state in many places. The fast candidate must preserve those
fault outcomes. A path replacement after the helper opens its FD is caught
by under-lock path/dev:ino checks. An in-place write to a pinned ordinary
file keeps dev:ino; fstat alone cannot prove the original bytes. A same-PID
`exec` also leaves a pidfd live. Therefore a fast path using only cached
bytes plus pidfds is **not qualified**. It needs an immutable code/receipt
mechanism or a demonstrated bounded fresh image/byte check that fits the
packet slot. This threat boundary must be explicit; arbitrary concurrent
root modification cannot be silently excluded when VM faults inject it.

The exact child check→exec gap is resolved only by the helper's independent
post-exec locked admission. STOP winning first must prevent the first send.
If the helper wins a send, STOP waits for the bounded syscall and prevents
the next. Intent-without-owner or owner-loss remains quarantine, never a
terminal success. The watcher may release its lock while awaiting a child
receipt only after the two-phase launch protocol is reviewed separately.

## Qualification gates

- A read-only QSDK capability receipt must prove or reject `pidfd_open`,
  lock behavior, and exact `/proc` image/FD readbacks on the installed
  5.4.213 kernel. A **separate bounded private no-payload** memfd probe may
  test `memfd_create(MFD_ALLOW_SEALING)`, exact `F_GET_SEALS`, and refusal of
  write and truncate after `F_SEAL_WRITE|F_SEAL_GROW|F_SEAL_SHRINK|F_SEAL_SEAL`.
  It must not alter device stage, service, network or radio state. Mainline
  feature dates are only design context.
- A fresh disposable VM must fault inherited FD aliases, nested lock use,
  lock replacement/symlink, receipt in-place edit, same-PID exec, owner and
  watcher death, STOP before helper admission, STOP during `sendto`, failed
  unlock, unknown caller reply and reboot/boot-ID change. Archive exact
  lock/packet/STOP/ACK monotonic ordering and all terminal receipts.
- Measure the complete per-packet barrier at 5,197 epochs: proposed budgets
  are average <100 µs, p99 <250 µs, worst <1 ms, with no packet after its
  physical cutoff and the registered delivery/fidelity bounds. These are
  admission targets, not measurements. The VM may prove mechanics; the
  installed QSDK needs a separately reviewed no-payload capability probe
  and its own latency proof before loaded traffic.

## Interim evidence choice

The existing guarded routed dual-flow run 3 delivered 4,055/4,055
nonce-filtered 1,200-byte packets on each 5 GHz and 6 GHz path over about
10 s, with >8 s overlap and terminal cleanup. It already supports the
claim of **simultaneous low-load routed delivery**. It does not establish
matched-service A/B/C gain, 5 Mb/s UDP+RTT fidelity, MLO identity, capacity
or airtime. Repeating a low-load payload run while relay `.51` tmpfs has
unqualified headroom and the new guardian is incomplete would not answer
the registered gain question. The prudent interim path is passive identity
and route/station telemetry using the existing evidence, with any new T2
probe subject to its own read-only admission. Defer the loaded pilot until
storage recovery, guardian/lock/STOP, helper ABI and rate gates are proven.

References: [QSDK radio capability matrix](t2-qsdk-radio-capability-matrix-2026-12-06.md),
[guarded dual-flow run 3](t2-dualflow-live-run3-2026-12-05.md),
[Linux `flock` open-file-description semantics](https://man7.org/linux/man-pages/man2/flock.2.html),
[`pidfd_open` history](https://man7.org/linux/man-pages/man2/pidfd_open.2.html),
[`memfd_create` sealing](https://man7.org/linux/man-pages/man2/memfd_create.2.html).

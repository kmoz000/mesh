# UDP immutable identity fault: source-only assessment

**Result: NO-GO for inode-only or pidfd-only UDP send authority.** This is a
source/design assessment, not a QSDK runtime result. No loaded UDP helper,
build, hosted VM, or T2 target was run for this note.

The installed devices report QSDK Linux 5.4.213, while the disposable
OpenWrt VM uses Linux 6.6.110. The current guard executes `/bin/sh` with a
staged script passed through `/proc/self/fd/N`; `/proc/PID/exe` therefore
identifies the interpreter, while the script bytes are a separate object.
Pinning only that script's device/inode cannot detect changed bytes written
in place. Pinning a pidfd or PID/start cannot detect a live process replacing
its image with `execve`; a shell-to-shell exec may even leave the interpreter
inode unchanged while the script FD changes. The existing RTT authority
reads both guard-script bytes and process FD/image on every send, but its VM
median authority cost is about 8.9 ms. The registered UDP period is
1.924187 ms, so copying that proof to each UDP packet is not a feasible
full-rate VM plan.

The sealed-memfd idea can make a *copy* of an authority record immutable;
it does not seal the original staged guard or helper file. Mainline Linux
supports memfd sealing and `pidfd_open`, but the QSDK kernel/configuration
and libc behavior are unmeasured. fs-verity documentation describes ext4
and f2fs support; the matched-service state is on tmpfs, and no installed
QSDK verity capability has been shown. No fast immutable-original proof is
currently available. Arbitrary concurrent root in-place edits remain a
replacement threat; treating them as impossible would weaken the reviewed
source fault model.

The minimal disposable fixture
`tools/test_t2_udp_binding_identity_vm.sh` is source-only. It performs no
socket or service operation. In a sentinel-checked QEMU guest, it will:

1. Run a staged shell guard through `/proc/self/fd/8`, record exact PID/start,
   `/proc/PID/exe`, script FD and staged inode/hash, then attempt to change a
   trailing comment byte without replacing the inode. It archives success
   or denial and requires unchanged inode with changed hash if the write
   succeeds. A denied write is evidence for that VM only, not QSDK.
2. Run a shell through FD8, pause it, then `exec /bin/sh /proc/self/fd/8`
   after rebinding FD8 to a different script. It requires the same PID/start
   and interpreter inode but a different script-FD inode while the process
   remains live. This directly tests why pidfd/PID/exe alone is insufficient.
3. Execute a **private copy of the guest BusyBox ELF**, attempt a same-inode
   write while it is live, and archive either a checked write denial or a
   same-inode hash change. This distinguishes the interpreted guard from an
   executing ELF; it is not the production UDP helper and says nothing about
   QSDK until a separately reviewed target capability probe.

The fixture takes only a 32-character lowercase hex nonce and creates one
fixed `/tmp/t2-udp-binding-identity-vm-$nonce` root0700 directory. Signal
handlers exit nonzero. Failure cleanup drains only the exact owned direct
child with bounded TERM/KILL polls, treats `T/t` as live, and records terminal
or inconclusive status; every normal and failure-path `wait` follows a
bounded exact PID/start zombie/absent check (15 s normal, 5 s TERM then 5 s
KILL in cleanup).
If the initial child start time is unreadable, the fixture records
`unknown_start_unresolved_vm_teardown_required`, does not signal an
unidentified PID, and cannot emit its success marker. The workflow must
prove guest VM teardown for that failure. The success marker follows exact
child terminal receipts. The stock
OpenWrt base image previously lacked `stat`, so any hosted workflow must
install/pin a checked utility before dispatch. None is prepared yet.

The fixture needs source audit, an exact-pin disposable workflow, and raw
artifact/hash gates before any VM dispatch. It cannot qualify the QSDK
behavior or the 1.924 ms per-packet budget. A fast candidate would need a
proved immutable original, a native single actor with an enforceable
no-reexec/no-write boundary, or fresh full checks that actually meet the
packet budget. Until one is demonstrated, defer the matched loaded pilot
and use the already archived guarded dual-flow run only for simultaneous
low-load routed-delivery evidence.

Sources: [QSDK capability matrix](t2-qsdk-radio-capability-matrix-2026-12-06.md),
[guarded dual-flow run 3](t2-dualflow-live-run3-2026-12-05.md),
[Linux `/proc/PID/exe`](https://man7.org/linux/man-pages/man5/proc_pid_exe.5.html),
[`execve`](https://man7.org/linux/man-pages/man2/execve.2.html),
[`memfd_create`](https://man7.org/linux/man-pages/man2/memfd_create.2.html),
and [fs-verity filesystem support](https://docs.kernel.org/filesystems/fsverity.html).

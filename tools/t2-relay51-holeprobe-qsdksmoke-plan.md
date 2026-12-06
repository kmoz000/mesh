# QSDK private tmpfs hole-punch probe — source design, live NO-GO

The hosted 800 MiB fixture proves only Ubuntu private-tmpfs mechanics. A
target-specific support probe would mutate **one newly created private file**
on .51's `/tmp` mount; it must never open `/tmp/log/all.log`, signal rsyslog,
touch agent.pipe, or alter configuration. No target run or binary copy is
authorized by this plan. At the last read-only sample, .51 had about 60 MiB
free, below the separate prefix-archive 64 MiB admission floor.
The hosted artifact omitted the 800 MiB synthetic inode, so its bytes cannot
be independently rehashed after runner teardown; its fixture checked the
sequence and size while that inode was live. The QSDK private-file fixture
must archive its small complete sample bytes as well as the checked digest.

The first C implementation is deliberately **VM-only**: default builds return
77 for `private`; only a build with `HOLEPROBE_VM_ONLY=1` and an exact
root-owned stage `.vm-sentinel` can reach the private-file operation. It has
no T2 stage owner or device guardian. This source tests the ABI and ordered
append/punch mechanics in disposable OpenWrt QEMU; a target-capable source
and new static binary would require a separate review and hash. The `clock`
subcommand is socket-free and works in default builds. The VM macro also
requires a QEMU/virt model, a virtio device, absence of T2 interface names
and address ranges, and the stage dev and mount ID to equal `/tmp` (which
must itself be tmpfs). The sentinel alone never admits the mutating branch.

## Frozen interface to review before implementation

- Compile a single static AArch64 ELF from a dedicated C source. The only
  mutating command would be `holeprobe private NONCE32 BOOT_ID`, where nonce
  is 32 lowercase hex digits. It derives exactly
  `/tmp/wmesh-rsyslog-holeprobe-$NONCE32/sample`; there is no arbitrary path,
  offset, length, service name, or device argument. A separate `clock` command
  can prove startup without opening a file. Build in an isolated hosted
  workflow; archive the actual ELF, `readelf` AArch64/static headers, source
  SHA-256 and binary SHA-256. The host must verify exact binary bytes after
  transfer. No release or target use from a source hash alone.
- A root-owned 0700 stage and root-owned 0600 `.host-owner` containing exact
  boot, nonce, and one-run token must exist before the helper starts. Reject
  symlink/broken symlink, hardlink, extra entries, wrong mount, wrong boot,
  existing nonce history, wrong executable hash, or uncertain `/proc`. The
  helper uses `openat` with `O_NOFOLLOW|O_EXCL` relative to a checked stage
  dirfd and creates only `sample` plus its fixed receipt files. The stage
  prefix must be inventoried on both .38 and .51 before and after.
- Before mutation, exact same-boot admission checks root WAN, direct .39
  control SSH, .51 wired rescue, relay routes/bridge/ifindices, `/tmp` mount
  identity, free-space and growth slope, log writer PID/start/fd11/dev:ino,
  crond and logrotate identities, and absence of other recovery stages. A
  fresh target sample must retain a separately reviewed ≥48 MiB abort floor
  plus at least 1 MiB margin for this tiny file; a probe at the current
  capacity is not approved merely because its payload is 64 KiB.

## Exact private-file operation

1. Read checked page size `P`; require 4096 ≤ P ≤ 32768 and power of two.
   Write exactly `P + 64` bytes to `sample` with a known nonzero pattern,
   fsync, and record dev:ino/nlink1, mode0600, size, st_blocks, SHA-256,
   page size and `/tmp` available blocks. With two bounded ≤64-byte append
   tags, the maximum final file payload is 32,960 bytes, below 64 KiB; the
   punched range is exactly `[0,P)`.
2. Fork one direct child, set `PR_SET_PDEATHSIG(SIGKILL)` and verify parent
   identity before release. The child opens only the checked sample inode
   with `O_WRONLY|O_APPEND|O_NOFOLLOW`, writes its own PID/start/FD receipt
   before any append, and waits on a parent-owned gate. The parent checks
   fdinfo `O_APPEND`, same dev:ino and live child identity. Two checked
   one-byte child-parent gates bracket the syscall: parent releases the first
   gate, child emits tag0 and its fsynced ACK, parent verifies tag0 bytes/size,
   punches exactly once and releases the second gate; child emits tag1 and its
   fsynced ACK. No parent punch occurs before tag0 ACK; no tag1 can precede
   punch completion. A device-local guardian is armed independently before
   releasing the first gate; a lost SSH
   caller must not leave a late writer or second probe.
3. Append a numbered short tag before and after one
   `fallocate(FALLOC_FL_PUNCH_HOLE|FALLOC_FL_KEEP_SIZE, fd, 0, P)` call.
   Bound each write, the syscall, CPU, wall and stdout/stderr; report numeric
   errno on any failure. Verify exactly one ordered copy of both tags, `P`
   zero bytes at offset0, unchanged 64-byte tail, unchanged inode and logical
   size except the two append tags, and checked st_blocks/df observations.
   Record writer gap and punch latency. A short write, unsupported syscall,
   blocked/D/STOP child, or unknown process state is inconclusive.
4. A terminal success receipt is durable only after the exact child has been
   reaped, output caps met, postflight health passed, and stage/service
   inventory matches the one-shot contract. Retire only the exact stage
   allowlist after receipts are archived off-device with hashes. Unknown
   terminal state quarantines the private file; no retry or replay of the
   same nonce.

The capacity gate must cover the **whole** bounded transaction, not only the
sample file: admission requires fresh measured log growth `G` bytes/s and a
fixed deadline `T`, with `/tmp available ≥48 MiB + 1 MiB private reserve +
ceil(G×T) + uncertainty margin`. A separate device-local monitor samples
free bytes/log inode/writer during the attempt and commits `stop.request`
before the 48 MiB floor; unreadable or rapid-growth samples quarantine.
The host must also monitor root WAN, direct .39, and .51 wired management.

## Qualification sequence

1. Static source audit of the C helper, host guardian and exact stage schema.
2. Hosted static ARM64 build, source/binary hash archive, and official OpenWrt
   QEMU private tmpfs fixture. Inject bad boot/nonce/mode/symlink/extras,
   unsupported fallocate, short write, SSH loss before child gate, SIGKILL
   after punch, SIGSTOP child/guardian, timeout, unreadable `/proc`, and
   partial retirement. Require raw receipts and terminal/quarantine proof.
3. Fresh read-only .51 inventory of page size, tmpfs mount, free-space/log
   slope, fd11 O_APPEND/PID/start/path/inode and root/.39/wired health. Only
   after independent review could a **separate one-shot private-file target
   transaction** be considered. Its result would establish only that this
   QSDK kernel supports a bounded private tmpfs punch with the observed
   append behavior. It would not authorize punching all.log or removing the
   off-device archive requirement.

The Linux manual describes tmpfs support for hole punching and requires
`FALLOC_FL_KEEP_SIZE` with `FALLOC_FL_PUNCH_HOLE`; a filesystem may still
reject the operation, so the QSDK behavior must be measured on its own
private file: https://www.man7.org/linux/man-pages/man2/fallocate.2.html.

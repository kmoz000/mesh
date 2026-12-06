# Grouped loaded transaction: disposable VM fault gate

Status: **source-only, unrun, live NO-GO**. `LIVE_ADMISSION` and
`GROUPED_LIVE_ADMISSION` remain false. No T2 device is contacted by this
workflow. The guest helper is a shell mock that prints headers and sleeps;
it sends no UDP or ICMP. The fixture checks transaction ordering only.

The branch-scoped workflow boots the official OpenWrt 24.10.4 ARM64 QEMU
image, verifies its published SHA256 manifest, requires a root-owned VM
sentinel plus QEMU/virtio identity, excludes T2 interfaces and addresses,
and executes the fixture through localhost SSH. A 360-second outer bound
and always-upload artifact retain raw stdout/stderr, source/image hashes,
procd JSON, process stats, transaction receipts, and the serial log on
failure. The fixture uses only two temporary /30 aliases on the existing
stock `br-lan` and checks original address, eth0 master, and management
route after exact alias removal. It never deletes the stock bridge.

Current VM cases:

1. Kill exact transaction PID/start after prepare. Commit must refuse and
   publish no target or child launch intent.
2. Pause commit after approval; kill exact transaction PID/start before
   recursive launch. No target/intent may appear after release.
3. Stop wins while commit is paused before approval. Commit must refuse.
4. Let the six-second prepare lease expire; commit must refuse.
5. Commit wins, then stop. Stop must return within 10 seconds; the
   transaction must fail without a success receipt; watcher, service and
   children must reach terminal state.

Each case retains a same-boot state tombstone. The fixture writes a
synthetic `storage.prune.done` only after exact terminal checks so the next
case can pass prior-state admission. This is **not** a test of the real
archive/fsync/prune protocol.

Remaining mandatory tests and blockers before hosted/live qualification:

- Kill a localhost SSH commit caller after the guest has approved, then
  prove whether the guest commit completes or fails. Do not interpret a
  guest shell kill as SSH reply loss. No second mutator may launch on an
  unknown reply.
- Measure prepare/commit request/reply brackets with injected 2–3.6s
  per-call delay. The six-second lease must either admit within the
  measured interval or abstain before publication.
- Force a **same-name, same-command, new PID/start** procd replacement
  between the last ownership check and name-based stop. Current source
  still has a time-of-check/time-of-use gap; VM diagnosis cannot itself
  confer live GO. Resolve by exact instance ownership or fail-closed
  replacement containment.
- Run the real ARM64 UDP and RTT binaries through their socket/ICMP ABI
  and integrate the separate storage archive/prune gate. The mock neither
  proves transport nor the 5 Mb/s offered-load result.
- Prove the host active-window monitor abort path and full one-shot host
  transaction. The grouped host methods are not wired into `run()`.

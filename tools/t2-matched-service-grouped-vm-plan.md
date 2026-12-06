# Grouped loaded transaction: disposable VM fault gate

Status: **disposable VM mock faults passed; live NO-GO**. `LIVE_ADMISSION` and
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

Hosted run 47607788046 also passed an actual localhost
SSH commit caller kill after approval; a health-stop interleaving while
commit is paused; and a same-name, same-command/new-PID procd replacement
while `disarm` is paused before name-based stop. It archives both host and
guest receipts and allows no second commit. The raw archive and 1487/1487
SHA manifest are at `docs/validation/evidence/t2-matched-grouped-transport-vm-run7-20261206`.
A VM-only recheck rejects a replacement observed during that pause; the
gap after recheck remains.

Remaining mandatory tests and blockers before live qualification:

- The localhost SSH and same-name procd cases passed a pinned hosted mock
  run; independent reviewer audit of the raw archive remains. The pure
  host test proves one commit call and exact-namespace stop requests on a
  lost reply, without qualifying target transport.
- Measure prepare/commit request/reply brackets with injected 2–3.6s
  per-call delay. The six-second lease must either admit within the
  measured interval or abstain before publication. Host source now has a
  separate 25-second commit **response** bound because launch waits about
  five seconds after the root's six-second **approval** lease. The new
  grouped-only `launch auto` computes target 15s ahead from the fresh device clock
  under `tx.lock` and publishes it in that same critical section after
  checking owner, approval, lease and remaining guardian time. Direct
  explicit-target launch keeps its [12s,15s] contract. The host overlap
  bound is prepare-receipt+33s versus relay-arm-request+45s because
  target publication is no later than prepare+6s and load ends target+10s.
  A pure test checks the distinct bounds. The disposable VM passed the
  current timing; injected 2–3.6s SSH latency proof remains.
- Resolve the remaining **same-name procd stop** time-of-check/time-of-use
  gap after the final ownership read. The new VM case tests only an
  observed replacement before that read; a VM pass cannot make name-based
  stop atomic. Exact instance ownership or fail-closed containment is
  still required for live admission.
- Run the real ARM64 UDP and RTT binaries through their socket/ICMP ABI
  and integrate the separate storage archive/prune gate. The mock neither
  proves transport nor the 5 Mb/s offered-load result.
- Prove the host active-window monitor abort path and full one-shot host
  transaction. The grouped host methods are not wired into `run()`.

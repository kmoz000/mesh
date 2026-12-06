# Disposable RTT posttarget VM gate (source only)

Live admission remains false. This is one fresh OpenWrt QEMU guest per mode,
with the existing sentinel and T2 interface exclusion. No binary or route is
staged on a target. The reviewed pretarget run 47639433237 established the
real watcher, transaction, socket-ready, pinned fd9 and calibrated zero-send
window; it did not publish a target or exercise `sendto`.

## First mode: early owned stop

Stage the exact reviewed root guard, root init, lockfd helper, UDP mock,
production RTT sender candidate, and VM target publisher, each under the
existing private stage and checked source/binary SHA. Render only the VM guard
helper path and binary SHA. Keep the 100-second watcher deadline and six-second
approval lease unchanged. Use one nonce and do not retry an uncertain commit.

Before `prepare`, start two independent `ETH_P_ALL` capture processes on the
checked sole `eth0` slave and `br-lan` master. Each emits an exact bound
PID/start/ifindex/monotonic receipt and one line per outgoing ICMP echo with
monotonic timestamp, interface, source/destination, identifier, sequence,
band, arm, and nonce match. Parse at most two VLAN tags, reject truncated or
unsupported frames, and require packet socket drops zero. Bind source
10.98.99.1 to br-lan. Map the two fake relay neighbors to the *observed*
QEMU gateway MAC already learned on eth0 so the packet must traverse the
checked bridge slave; archive route, neighbor and FDB identity.

Call `prepare` and `commit` through the pinned lockfd wrapper only after exact
watcher/transaction/RTT child and socket-ready receipts. Require canonical
root0600 nlink1 `publish.intent`, `launch.target`, `publish.done`,
`child.rtt.target.ready`, and `launch.ready`, with boot/nonce/arm/ifindex,
dev:ino and monotonic lead checks. The capture must show the first several
unique WMIC A/6 epochs after the published first planned time, with no source
echo before the durable target receipt. Both interfaces must report the exact
same contiguous epoch, identifier, source, destination, and nonce records.
Each interface's timestamps must increase; paired timestamps may differ by
at most 500 ms. The fixture archives both timestamp series and every paired
delta. It checks the final packet count against the sender's `sent` summary.
This records observed timing, without treating capture timestamps as a proof
of the sender's 25 ms kernel send deadline. The observer is independent of
the sender CSV.

Issue `stop` through the same fd9 lock after a narrow positive packet window.
Record stop invocation and return monotonic times. Capture continues for at
least two seconds after stop return, then requires no later source echo.
Require exact child/transaction/watcher PID/start terminal, service `{}`,
stop/verify/disarm receipts, and byte-equal stock address/route and synthetic
neighbor baselines. Archive raw guest files and a verified SHA manifest before
interpreting marker or exit status. A failure retains raw state and does not
invoke a competing mutator.

This mode only proves a short postpublication send window and bounded stop.
It does not prove 600 epochs, loaded UDP overlap, RTT replies, target QSDK
behavior, or a deterministic stop-versus-send lock interleaving.

The first attempted posttarget run failed before UDP ownership with
`sender_not_ready`; it remains unqualified. The diagnostic revision keeps
all admission and terminal gates. A 20-tick, read-only commit timeline records
monotonic time, exact original watcher PID/start state, target/done presence,
UDP intent/owner presence, and stop presence. On failure it archives checked
target/done/owner receipt prefixes (256 bytes each), bounded 64 KiB RTT and
UDP flow prefixes with observed sizes, one raw procd snapshot, and the final
capture summaries/drop counters after the bounded 35-second observers exit.
This added sampling can perturb QEMU timing; its result is diagnostic only.
The source candidate now has a distinct under-lock, fresh-clock late-skip
result immediately before `MSG_DONTWAIT sendto`, plus a conservative
post-syscall `late_send` row/status if measured completion exceeds the 25 ms
cutoff. A late packet already emitted cannot be recalled; any such row fails
qualification. VM-only aggregate timing records nonblocking lock wait,
receipt/proc/guard identity checks, the two full guard scans, tail checks,
sendto and unlock. The watcher writes a VM-only exact PID/start/time/reason
exit receipt, and failure capture includes bounded logread and flow prefixes.
These diagnostics do not enlarge the sender's 25 ms cutoff or device deadline.
The VM publisher now emits a preclaim refusal stage and a fresh monotonic
sample with the parsed six-second expiry, exact transaction/RTT/watch PID-start
tuples and lock dev:ino to the captured commit stderr. The VM guard records
publisher entry/return monotonic brackets and rc in its private state. These
receipts distinguish lease expiry from an owner/lock/namespace refusal without
granting a second publication attempt. The concurrent 20-tick monitor remains
diagnostic and may still alter scheduling; an uninstrumented comparator is a
separate reviewed run if needed.

## Later modes

1. Full 600 epochs: independent 30-second packet timestamp stream; exact
   unique sequence 0–599, 20pps schedule and path/nonce binding, zero drops,
   sender CSV reconciliation, terminal/network proof. Do not infer throughput.
2. Stop at send boundary: add a VM-only pause immediately before lock acquire
   and another while the lock is held before `sendto`. Prove the stop-wins
   case sends none after stop and the send-wins case admits at most the one
   already authorized syscall. The hook must be compiled out of the candidate
   production source and reviewed separately.
3. Caller loss, owner death, SIGSTOP/output blockage, lock inode swap,
   target/done loss, and procd replacement remain separate fault gates.

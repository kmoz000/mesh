# Dual routed UDP one-shot guard: offline candidate

**Status: source-only, hardware NO-GO.** The production ARM helper hash is
intentionally `UNBUILT_SOURCE_ONLY`; admission fails until a reviewed build
replaces that pin. No service is installed or enabled at boot.

## Local transaction

Stage the same reviewed helper and guard under separate root-owned, private
0700 tmpfs directories on `.38` (`root`) and `.51` (`relay`). Stage the
matching procd init script there, never under `/etc/init.d`. Pin all three
file hashes, modes, boot IDs, the 128-bit run nonce and both interface indices
off-device. The guard API is:

```
guard.sh preflight root|relay BOOT NONCE IFINDEX_5 IFINDEX_6
guard.sh arm       root|relay BOOT NONCE IFINDEX_5 IFINDEX_6
guard.sh launch    root START_MONO_NS
guard.sh stop      root|relay
guard.sh verify    root|relay
guard.sh disarm    root|relay
```

Each `arm` records a monotonic deadline no more than 60 seconds away and
starts an exact procd watcher. The relay watcher launches both receivers and
requires their readiness. The root watcher waits for `launch`, allowing the
10-second idle baseline after relay readiness. The root host computes one
future target with `t2-dualflow-udp clock` and passes it to both transmitters.
The host must require at least 50 seconds remaining on each watcher at relay
readiness and enough root time for target, load, post-baseline and cleanup.
Root launch, watcher intent reservation, and stop-request writes share a
bounded nonblocking flock. The final `launched` acknowledgement is made under
that lock after both sender readiness receipts, so an earlier stop cannot be
reported as a successful launch.

Before each child fork the watcher writes an intent. The child writes a
boot/nonce/PID/starttime receipt before `exec`; a respawned watcher only drains
children and cannot start replacements. Missing or unreadable receipts and
`/proc` identities quarantine the trial. Terminal `stopped` is written after
exact child exit, active/quarantine removal, and `verify` rechecks both
receipts. The first watcher atomically creates `watch.initial` before it can
publish readiness or fork; arm only verifies that receipt. `disarm` stops only the verified procd instance and checks the
arm-time, pre-stop, and post-stop watcher identities plus service absence. A retained state directory
is the consumed one-shot receipt, not a replayable start state.

The guard never changes a route, bridge, firewall, radio or power state. The
controller must independently monitor root WAN, `.39`, both associations,
neighbor/FDB mappings, route and bridge identity, and root→`.51` eth5 wired
rescue. On any failure it calls stop/verify/disarm through bounded SSH while
the local watcher remains the cleanup backstop. Retain state if terminal proof
fails; never run a second transaction from the same receipt.

## Gates before hardware

1. Pin a static production ARM helper and exact SHA in the guard; confirm
   stage/init hashes and the two distinct receiver binds on the target kernel.
2. Disposable OpenWrt/procd fault tests: kill watcher before/between child
   intents and receipts; late child; SIGSTOP child; unreadable/reused PID;
   procd stop returning early; foreign service; start/stop race; target expiry;
   and output limit. Assert no second child and no false terminal result.
   The source-only fixture currently covers a watcher SIGKILL before its
   initial receipt, a pre-child-receipt watcher SIGKILL followed by delayed
   child receipts, normal dual receiver readiness, a SIGSTOP watcher that
   makes bounded stop fail until an external actor resumes it, and root
   launch/stop crossing the VM-only final-acknowledgement pause. It has not run.
3. Independent reviewer audit of exact production hashes and host one-shot
   transaction. Prove root→`.51` eth5 SSH survives the trial and ensure
   complete postflight absence and unchanged network state.

Residual caveat: a watcher that remains alive but hangs in a kernel/procd read
cannot enforce its own deadline. VM fault coverage and independent wired host
cleanup are required; this source candidate alone is not a 60-second hard
cleanup guarantee.

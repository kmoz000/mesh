# Matched clock real-artifact VM integration

Source-only plan; no T2 execution or deployment.

## Inputs and identity

- Production clock leaf: SHA-256 `156d1f5b86b344b7295babf0e0bcb386434911b70acf414d2df367df7e89d946` from hosted run 47577444744.
- UDP clock: SHA-256 `adfa144d027adeac886eeac2d877bf39a0133db883cb13c3983676dd30505e84` from hosted run 47574439106.
- ICMP RTT clock: SHA-256 `f10863d0e3d9abd24e4124c3fc59328aec795627d0c582f6294a562b624c8f3b` from the archived static ARM64 release.
- Stage the three binaries as `leaf`, `udp-clock`, and `icmp-rtt` in a new private `0700` `/tmp/wmesh-matched-clock-abi-<nonce>` directory. Use two distinct nonces for simulated root and relay. Each file must be root owned, regular, executable `0700`, link count one, with the pinned hash.
- The VM-only admission gate requires the disposable sentinel, QEMU model plus virtio, root UID, and absence of all T2 backhaul interfaces. It refuses a real T2 even if a sentinel is misplaced.

## Minimal guardian

Use a separate one-shot procd service per role with **no respawn**. Keep the existing matched-service load guard unchanged: its `launch` path opens probe sockets and its binary pins predate these clock artifacts. Watcher death before a complete terminal receipt quarantines the stage.

The procd command runs a VM-only clock guardian shell. It records boot ID, watcher PID/starttime, and a unique nonce in checked `watch.initial` and `watch.ready` receipts before launching any leaf. The host records the matching procd instance command/PID/starttime in `service.owned`. The watcher launches UDP then RTT sequentially through the production leaf with FD3 as a private FIFO. For each child it commits intent and forks under a shared decision lock, closes the inherited lock FD in the child, releases the lock while waiting for the child-owned boot/nonce/PID/starttime owner receipt, then reacquires it before any gate release. The release requires no stop request, unchanged boot and exact watcher/child identities, and at least six seconds before the finite deadline. It then waits for the exact child and checks exit zero plus one decimal monotonic timestamp in its private regular stdout file. Each receipt and output file must be root owned, mode `0600`, regular, link count one, and at most 4096 bytes. Stop writes its marker under the same lock, so a stop that wins cannot be followed by a gate release.

The watcher writes `complete` only after both clock invocations and their terminal process checks. After an exact `stop.request`, it writes `stopped` **but remains the original live procd instance** until `disarm`. Disarm rechecks its exact procd command/PID and `/proc` starttime against `watch.ready` and `service.owned`, then asks procd to stop that instance and waits for both its exact process exit and service absence before `disarmed`. A same-name, same-command replacement with a different PID/starttime must be rejected. The host also checks boot/nonce, both child exits, and no active child. Any missing/unreadable receipt, unexpected respawn, process reuse, STOP or D state is unresolved and retains the stage.

## Disposable test

Pin all three archived binaries and the guardian/init/fixture source hashes in one isolated ARM64 workflow. Install only official OpenWrt 24.10.4 QEMU images after their published SHA checks. Run two role stages in the guest with distinct nonces, producing four numeric `clock` outputs through the production leaf. Capture guest stdout/stderr, all receipts, `ubus -S` service snapshots, `/proc` identity snapshots, and pre/post interface, route and rule inventories. The inventories must match. Bound the guest run by an outer timeout and always retrieve the private stage archive before checking markers. A failed or timed-out run stays inconclusive; retain its raw artifact.

This proves actual artifact ABI and procd/leaf lifecycle only inside disposable QEMU. It cannot establish T2 CPU headroom, radio safety, or live target cleanup. A separate target admission and independent deadline owner are required before T2 execution.

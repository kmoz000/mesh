# Guarded T2 root controller persistence

This Linux ARM64 tool upgrades the single stock QSDK root registration after the temporary controller trial has restored stock. It expects the physical pair's installed administrative binding, an enrolled reporting relay, and an independently checked replacement init/config rendering. Keep normal service reloads and all other configuration writers out of the transaction. Only the watchdog subcommands perform the live transition. The service definition stays registered throughout the trial.

Build the helper, transfer it, the validated candidate ELF and packaged init to a private root-owned tmpfs staging directory, and run remotely as root.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -buildvcs=false -trimpath -ldflags='-s -w' -o persist ./tools/t2-parent-controller-persist
```

```sh
./persist prepare "$TOKEN" "$STAGED_CAMESHD" "$STAGED_INIT" \
  "$CANDIDATE_SHA" "$NEW_INIT_SHA" "$STOCK_INIT_SHA" "$STOCK_UCI_SHA" \
  "$COMMISSIONED_BINDING_SHA" "$INDEPENDENTLY_RENDERED_UCI_SHA"
./persist activate "$TOKEN" "$STOCK_ELF_SHA"
```

Use a fresh 16-digit lowercase hexadecimal token. Preparation requires the candidate path `/usr/sbin/cameshd` to be absent. It checks available overlay space, captures root-owned original files and places a temporary dispatcher at the trusted, existing `/etc/init.d/wmeshd` entry point before live writes. The helper verifies the existing S99 symlink and never writes to `/etc/rc.d`. The candidate and its staged persistent copy share a single inode. The watchdog holds the temporary trial tool's lock. All mutating children run under its deadline. The 240-second window starts during preparation.

Read `/etc/wmeshd/parent-controller-transition/respawn.verified` for the verified second controller PID/start ticks. Check the root and relay service, associated station, AP ownership, and source-bound traffic independently before requesting commit. The helper verifies the expected startup file hashes, process, mounts and new reports from every commissioned relay. A commit request waits for the watchdog's durable decision.

```sh
./persist commit "$TOKEN"
```

To abandon before commit, run `./persist abort "$TOKEN"`. The private `rolled-back` receipt confirms restoration. The `apply.log` and `finalize.log` records provide any refusal reason. When an external actor replaces the service registration or a destination file, the guard preserves the recovery state and refuses to signal an unrelated process. Before a commit decision, the original UCI remains active for the independently started root AP. On a new boot, the S99 dispatcher restores stock and starts the original service for an uncommitted transaction. Once a durable commit decision exists, the dispatcher can finish publishing the verified new UCI and packaged init before starting the service. An unrelated administrator disabling the existing S99 link also disables ordinary service startup.

A committed root keeps both owned mounts for its current boot. An ordinary reboot clears those mounts and starts `/usr/sbin/cameshd` through the packaged init. After confirming reboot startup, or after verified rollback, run `./persist retire "$TOKEN"` to keep the small audit receipt and release the transaction's disk space.

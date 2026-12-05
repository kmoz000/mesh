# Disposable BusyBox qualification for inert-stage host

Status: **fixture source drafted, unrun; no hosted run or T2 staging.** The pure
host suite checks transaction decisions, but does not execute the generated
shell on OpenWrt. `tools/t2-matched-service-inert-stage-vm-generate.py` renders
the exact production shell from the pinned harness for the guest boot ID;
`tools/test_t2_matched_service_inert_stage_busybox_vm.sh` executes the cases.
The generator's pause additions are VM-only and require exact source-shape
matches before rendering.

Use the previously pinned official ARM64 OpenWrt QEMU image on a hosted Ubuntu
runner. The fixture must prove it is in QEMU (`virtio`/DMI plus a guest-only
sentinel), reject T2 interface names and addresses, bind SSH to localhost,
and enforce a 180-second guest timeout. Pin the exact harness, test, readback
helper and image SHA256. Archive raw stdout/stderr, `/tmp` mountinfo, boot ID,
procd names, file stat/hash, and a SHA256SUMS even on failure. Do not transfer
the production binaries to a T2 as part of this qualification.

## Guest fault matrix

1. **Normal create and retire:** Run the production-generated `create_script`
   with the guest boot ID and a fixed test txid. Require exact deterministic
   path, UID0 mode0700 directory, complete UID0 mode0600 `.owner` with link
   count1. Stream a small test payload through `transfer_script`, then run
   `inspect_script` and `retire_script`. Prove no path, symlink, procd instance,
   process, route or firewall change remains.
2. **Local lost-reply surrogates:** Complete `create_script` on the guest while
   discarding its stdout, then independently read deterministic path/owner and
   retire. Separately pause a VM-only copy after owner validation but before
   final path `printf`, kill its exact guest shell, retire, release its pause
   marker and prove no late recreation. These cases exercise owner recovery
   and shell ordering; they do **not** prove SSH transport loss.
3. **Crash before owner commit:** Pause after exclusive `mkdir` but before the
   owner write, then SIGKILL. Exact retire must reject the ownerless directory;
   the fixture may remove it only after recording quarantine and verifying it
   is empty, UID0, mode0700, and isolated in the disposable VM. This case is a
   known live GO blocker if automatic cleanup is required.
4. **Foreign path:** Precreate the same deterministic path with an incorrect
   owner or symlink. Create/retire must refuse alteration. Record before/after
   inode, mode and content hash.
5. **Retained guard state directory:** Create a VM-only
   `/tmp/run/wmesh-matched-service-v1-root-trial-watch` directory with sentinel
   content. `inventory_script` must exit nonzero and leave it byte-for-byte
   intact. Remove only this fixture-owned directory after checked readback.
6. **Active procd name:** Add a disposable procd service whose name begins
   `wmesh-matched-service-v1-`; `inventory_script` must reject it. Verify its
   PID/starttime and service JSON are unchanged by inventory, then delete the
   fixture service with exact ownership proof.
7. **Unknown boot and `ubus` failure:** Use a stale boot parameter and a VM-only
   `ubus` failure shim separately. Both must fail before creation or deletion.

No test may turn an SSH loss, timeout, unreadable owner, nonempty history or
failed cleanup into `verified_inert_stage_retired`. The current harness has no
device-local cleanup actor; its deterministic path permits exact recovery only
after `.owner` is committed. This fixture is required before any live staging
review, and a passing fixture would still require fresh T2 read-only gates.
**Separate live GO gate:** a hosted localhost SSH fault must kill the actual
SSH caller after the remote owner receipt commits but before stdout delivery,
then independently inspect the guest path, retire only exact ownership, and
prove no late remote recreation. This has not been implemented or run.

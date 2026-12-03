# Portal rollout recovery candidate — isolated offline checkpoint

**NO-GO for production.** This branch contains a design for the FD9/orphan-child problem and a disposable systemd fault test. The systemd test has not run; source review and its result are required before staging or deploying anything.

Branch/worktree: `test/portal-rollout-ci` at `build/portal-rollout-ci-worktree`. The GitHub Actions workflow runs only on pushes to that isolated branch; manual dispatch remains available if the workflow later reaches the default branch. It has no production credentials or targets.

| Artifact | SHA-256 |
| --- | --- |
| Rollout script | `4b633aaf2479e5fd0059ec09dd900fb9ab9bd1e786f4fe59b34322b49c1ad74c` |
| Local mock test | `2cf39ff7619c7bfc9b2c3badfdec3b42156e068c63b2dffcb2b9e85ca2e3c7b8` |
| Disposable systemd fault test | `9a7896319b84b24dc531e3c146086dd05132bab3f0eac8fd04d9afd96b1735ec` |
| Start service template | `b8e5511301c300d80e80971fab3357a0912bad128e35862ba115f86a9866389e` |
| Rollback service template | `c9801060b4b349d90f26b55f584bd1fcfe82ded7a052c3b56ce19b5cad8f2d83` |
| Watch service template | `e8a57a4036a430a60b30ca29df9e7d86aafd849d56c60d0fcf6462e0d4089615` |
| Tenant rescue drop-in template | `f582a6b47a449cf85191fcb937a9ec86c1a1f3605acc528cb5211dc19c746d56` |
| Isolated-branch GitHub Actions workflow | `add836f443f86b2ed64ef0a2465588115ac3bf0d5f648c5c189362faf32e291a` |

The script pins the current tenant binary SHA `9c17c7d8...`, final standby-only packed candidate SHA `25bc1f54...`, old Devices asset SHA `f4d6edec...`, and new `Devices-BgDTZs6X.js` SHA `db284c6b...`. Both Host headers must serve HTML whose entry chunk names the exact Devices asset; the asset bytes and process hash are checked. External proof is bound to boot, transaction ID, candidate hash, and new asset hash. A same-filesystem `pending` → `committed` rename is the sole commit boundary.

For mutations, a fixed `Type=oneshot` start or rollback unit owns the whole command tree with `KillMode=control-group`; the watchdog is a separate enabled service and invokes the rollback unit on deadline, reboot, or failed start. The tenant's `ExecStartPre` drop-in restores old binary bytes before service startup when a pending transaction crosses boots. FD9 remains inherited by mutating children, so flock cannot be taken by another writer before systemd drains the transaction cgroup. The disposable Ubuntu test specifically kills the transaction main while an `install` child is blocked, releases that child late, and requires no late candidate publish plus verified old service and assets. It also tests loss of the initiating client, watchdog retry, and boot-order simulation.

Only `bash -n` was run after these changes; it passed. Local suites and VM work were deferred because Mac swap was above 1 GB under the user's resource rules. The workflow is a **proposed safe remote CI route** on a fresh GitHub-hosted Ubuntu runner with no production credentials or network targets. The fixture refuses any pre-existing Wantastic systemd unit or unit directory before registering cleanup. Remote CI results are required before this script can support a deployment decision.

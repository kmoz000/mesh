# Portal rollout recovery candidate — isolated offline checkpoint

**NO-GO for production.** This branch contains a design for the FD9/orphan-child problem and a disposable systemd fault test. The systemd test has not run; source review and its result are required before staging or deploying anything.

Branch/worktree: `test/portal-rollout-ci` at `build/portal-rollout-ci-worktree`. The GitHub Actions workflow runs only on pushes to that isolated branch; manual dispatch remains available if the workflow later reaches the default branch. It has no production credentials or targets.

| Artifact | SHA-256 |
| --- | --- |
| Rollout script | `5dff2892f5ac88e9a1e71329479f1ba3c3c42f75f37c6936b578b3b76742b33d` |
| Local mock test | `25044aba3abe59229b0ec8ff97a89ccf8c0d2164e9f696cf759183c5b6c29894` |
| Disposable systemd fault test | `2b400404a3f53b6e7665f9a37bf2c76336d1f693c109f87feb7118c0748d9e02` |
| Start service template | `b8e5511301c300d80e80971fab3357a0912bad128e35862ba115f86a9866389e` |
| Rollback service template | `c9801060b4b349d90f26b55f584bd1fcfe82ded7a052c3b56ce19b5cad8f2d83` |
| Watch service template | `e8a57a4036a430a60b30ca29df9e7d86aafd849d56c60d0fcf6462e0d4089615` |
| Tenant rescue drop-in template | `f582a6b47a449cf85191fcb937a9ec86c1a1f3605acc528cb5211dc19c746d56` |
| Isolated-branch GitHub Actions workflow | `3596a82c7401f193cb3c37a2f93cc7414ee7def6fa38075f7c6ba9247df73bd3` |

The script pins the current tenant binary SHA `9c17c7d8...`, final standby-only packed candidate SHA `25bc1f54...`, old Devices asset SHA `f4d6edec...`, and new `Devices-BgDTZs6X.js` SHA `db284c6b...`. Both Host headers must serve HTML whose entry chunk names the exact Devices asset; the asset bytes and process hash are checked. External proof is bound to boot, transaction ID, candidate hash, and new asset hash. A same-filesystem `pending` → `committed` rename is the sole commit boundary.

For mutations, a fixed `Type=oneshot` start or rollback unit owns the whole command tree with `KillMode=control-group`; the watchdog is a separate enabled service and invokes the rollback unit on deadline, reboot, or failed start. The tenant's `ExecStartPre` drop-in restores old binary bytes before service startup when a pending transaction crosses boots. FD9 remains inherited by mutating children, so flock cannot be taken by another writer before systemd drains the transaction cgroup. The disposable Ubuntu test specifically kills the transaction main while an `install` child is blocked, releases that child late, and requires no late candidate publish plus verified old service and assets. It also tests loss of the initiating client, watchdog retry, and boot-order simulation.

Mac test suites and VM work were deferred because swap was above 1 GB under the user's resource rules. `bash -n` passed. Hosted Ubuntu combined run [47225869655](https://github.com/kmoz000/mesh/actions/runs/47225869655) passed transaction mocks and normal watchdog rollback, SIGKILL of the start-unit main while `install` was blocked with no late publish, initiating caller loss, and simulated reboot order with exact old process/asset health. The fixture refuses any pre-existing Wantastic systemd unit or unit directory before registering cleanup. Production's existing `runtime.conf` resets `ExecStartPre` after a `90-` drop-in, so this revision names the rescue drop-in `zz-portal-rollout-rescue.conf` and the disposable systemd fixture includes an explicit runtime reset. Independent reviewer signoff and production-specific staging checks are still required before deployment.

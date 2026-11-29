# QSDK procd dummy-service diagnostic, 29 November 2026 UTC

Target: relay T2 `10.255.255.39`, boot ID `ca6c9a17-1b59-4e82-9844-dee69d2c5a70`. The disposable service name was a fresh `cameshd-procd-trial-<16 hex>` for each attempt and ran only `/bin/sleep`. No production service, radio, route, or overlay file was changed. The helper came from the successful ARM64 CI archive for source `998fbb21de50ac8c8f0f44e1e44ab9ec6975c819` with SHA-256 `995b16bedb4ef79a887de41c3eecd8a60e9c10f7499907c4f9d55f78a5465575`.

| Attempt | Observed result | Cleanup |
| --- | --- | --- |
| 1, 20:05 UTC | Preflight stopped before dummy registration because QSDK BusyBox `tr` treated `[:space:]` as literal characters. | The staging timer removed its tmpfs files; no service was created. |
| 2, 20:07 UTC | Transfer timed out over the management overlay; the partially copied helper never ran. | The staging timer removed its tmpfs files; no service was created. |
| 3, 20:09 UTC | Compressed transfer worked. Arm stopped before registration because QSDK BusyBox `sleep` rejected `.1`. | The staging timer removed its tmpfs files; no service was created. |
| 4, 20:11–20:13 UTC | Registration and delete worked. A 3-second delayed registration was detected by the 10-second absent-service fence. The nominal 12-second action also arrived inside the fence, and cleanup failed because the helper had removed `restart.group` after completion while `late.pending` remained. | The unique dummy service was manually deleted, its completed action was verified absent, and its tmpfs state was cleared with the exact guard. |

After attempt 4, `ubus service list` contained no `cameshd-procd-trial-*`, no `/tmp/cameshd-procd-dummy-*` directory remained, and PID 3946 still resolved to `/usr/sbin/wmeshd`. The production binary and init-script SHA-256 values remained `921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647` and `a3f0ce8e57ea63b843c9f94b72d7e7f8a5389354008509550e8b0486c96e35f1` respectively.

The observed short-delay result confirms the ten-second fence detects a procd registration that occurs while it is watching. It does **not** prove that a registration queued beyond the fence is impossible. The failed cleanup is a release blocker. A completion receipt, staging-time budget, and latency-tolerant long-delay test must pass local faults and a fresh target diagnostic before this can qualify a production `cameshd` rollout. Even a passing dummy-service diagnostic would not qualify the live rollout by itself.

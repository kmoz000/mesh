# Root eth0 rescue51 disposable VM fault run

[GitHub Actions run 47513559267](https://github.com/kmoz000/mesh/actions/runs/47513559267)
completed successfully on hosted Ubuntu arm64 with disposable OpenWrt 24.10.4
armsr/armv8 under QEMU. The workflow used localhost-only guest SSH and mocked
iptables. No production or T2 device was changed.

The uploaded `source-sha256.txt` pins actor
`fc720a8092382ccfa32cdcf8c14b398f3241ecd1e72ad9a5255f7ca15ea49549`,
init `23b1e8ad9fcfc1231ddea51a95a2384045932f94341281e039d188738946cfea`,
VM fixture `49bf48527586c46fee33c08a5f9f017a7d305eb5e65d644becfceb122a75aa74`,
and local test `295f9df471fbff63fef0ff5ac631ceaedbc8f0a42202879dcbff8a002df10d37`.
The runner verified official OpenWrt SHA-256 sums before boot.

The guest fault output contains all six exact pass markers:

| Case | Result |
| --- | --- |
| Stop before open | passed |
| Open lock held before stop, observed failed `flock -n 8` | passed |
| Watcher SIGKILL and procd respawn | passed |
| Caller HUP with independent watcher cleanup | passed |
| Pre-receipt late child after opener death | passed |
| First delete child ignores TERM, then exact KILL/retry | passed |

No `timeout_` or `vm_fixture_quarantined` marker appears in the uploaded
result. The fixture's EXIT cleanup removes its state only after procd service
absence, exact watcher PID exit, no mock ACCEPT rule and no quarantine. QEMU
was then terminated by the host workflow. Five local chain/read-error mocks
also passed. Earlier failed hosted runs 47511885252, 47512201190 and
47512672841 diagnosed fixture output/diagnostic issues; run 47512991747
passed the first four cases and exposed missing fixture predicates. These
failures are not evidence of a live firewall change.

**Live status remains NO-GO pending independent review.** This VM uses a
mock firewall and a caller-HUP surrogate. It does not prove real root eth0
iptables/MAC behavior, .51 SSH forwarding, pinned host-key acceptance,
root WAN/6 GHz continuity, or end-to-end rescue after actual SSH transport
loss. The source-only plan is
`docs/validation/t2-root-eth0-rescue-51-plan-2026-12-05.md`.

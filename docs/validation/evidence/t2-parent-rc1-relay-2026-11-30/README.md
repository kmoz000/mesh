# RC1 normal agent admission on the live relay T2

On 2026-11-30, relay `.39` briefly ran the actual RC1 `cameshd agent` role from a private executable with SHA-256 `ea850862469a017c35068491759fe7d4e2728cdfd6a9aa3ec16f24a06f8050c8`. Root `.38` independently ran the matching RC1 controller. Its companion receipt is `docs/validation/evidence/t2-parent-admission-rc1-2026-11-30/README.md` (commit `f195779c`). This was an admission and report test on the existing 6595 MHz, 160 MHz backhaul; neither radio was retuned, and there was no alternate parent or commanded parent switch.

The installed `.39` service was a legacy `/usr/sbin/wmeshd` agent, SHA-256 `921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647`. Its current UCI config lacks `parent_mode`, `parent_source_ip` and `parent_root_ip`, and has an MLO SSID configured. The normal capable init path therefore cannot activate the parent actor from this untouched stock profile. For this bounded test, an Ethernet-origin guard parked the legacy procd service and launched one RC1 normal agent process with temporary single-link environment and parent-trial flags. No installed binary, UCI config, radio channel, power or supplicant profile was changed.

Before admission, the guard verified the kernel boot, both config digests, independent Ethernet carrier, source-bound 10.98.98.2→10.98.98.1 path, STA `wmbhsta0` ifindex 350/MAC `00:03:7f:12:1b:1b`, source IP, SAE `COMPLETED`, unpinned current network ID 0 and BSSID `02:03:7f:12:dd:df`. RC1 `parent-capable relay` preflight returned success. The guard wrote a fresh root-owned mode 0600 adopted-profile marker with those exact STA facts, then started one RC1 agent under a 155-second local watchdog. `guard.sh` is the exact test fixture, with only this T2 pair's identities and no credentials.

RC1 PID 4248 reported `agent backhaul observed: wmbhsta0 <-> 02:03:7f:12:dd:df`; the [allowlisted status](status-allowlist.json) showed controller `3800…0038` alive, backhaul managed/up on the single path, 46 reports sent, and zero authentication failures. Root independently decoded authenticated v3 reports and ACKs through sequence 69, with the expected node and AP station identity and no queued parent directive. The [source-bound ICMP log](ping.log) contains 53 consecutive replies, sequence 0–52, from the root during RC1 operation. The status and ping observations establish live admission and forwarding, not a successful parent switch.

At relay uptime 359517.50, the guard explicitly stopped RC1 and restarted the installed legacy agent. The [final readback](restored.txt) verified the original boot and exact UCI/wireless hashes, stock agent as sole owner, unchanged STA ifindex/MAC/SAE association and 6595 MHz path, wired carrier, source route and a fresh root ping. The marker, RC1 process, watchdog and all private staging were removed. No hardware actor remains armed.

## Read-only source membership check after restoration

A separate clean `vcs.revision=1e964e651c108c639995f381c4dc26a604c8e36b` binary (SHA-256 `a4086cbac1058bfb1b3269ea0714298902e3f58b777eae525b789a3540633129`) was run from a disposable `/tmp` stage without service or radio changes. Its [`parent-capable source` receipt](source-membership.txt) returned `10.98.98.2` for root `10.98.98.1` on live station `wmbhsta0` (rc 0). Passing `eth0` instead failed as an interface that was not a live managed station (rc 1). Passing overlay management destination `10.255.255.38` with `wmbhsta0` failed because the route used unrelated `wantastic0` (rc 1). The temporary binary was removed. This validates source derivation against the real physical backhaul; it does not activate parent mode on the unchanged stock UCI profile.

## Published RC2 archive checked on the physical relay

The actual released ARM64 archive, SHA-256 `6f4ac6a141d512ceaea1c15ff69594cec8c414a3d8a4bbf356e487784b709006`, was copied into a private `/tmp` directory on `.39` without installing a service. Its extracted `cameshd`, SHA-256 `a8e6d07df6df76101c9dcd217082bea3bd6c01e13c769ac102e60f7b2cb9de11`, reported `cameshd v0.2.0-rc.2` (rc 0). [`parent-capable source` on the released binary](rc2-published-readonly.txt) again returned `10.98.98.2` for physical root `10.98.98.1` on `wmbhsta0` (rc 0); the overlay destination and `eth0` comparator each failed with the expected reason (rc 1). Boot, config digests, original legacy PID, 6595 MHz association and both routes were unchanged, and the private archive stage was removed. Manual `tar` extraction retained archive UID 1001/mode 0700; the release installer separately copies to root-created files and sets executable mode 0755.


## Read-only future relay init render

The host helper can now evaluate the packaged relay init against a live pair using their authenticated SSH aliases. The relay stage must already contain the checksum-verified candidate `cameshd` and packaged `init`. The root needs the read-only commissioning subcommand. Example invocation from the repository:

```sh
python3 tools/commission-parent-bindings.py -F ssh.conf --root-bin /usr/sbin/cameshd --render-relay /tmp/verified-relay-stage root-alias relay-alias
```

The helper verifies enrollment and the SAE/PMF association on both ends. It enumerates IPv4 assignments on the matching root AP and the associated relay station or their bridge masters, requires a unique mutually on-link pair, and checks the root's source-bound return route. The relay candidate independently resolves the source through its live station. An ambiguous pair, management route, conflicting preconfigured source, changed association, or difference in the existing procd environment fails the render. The helper records the proposed UCI checksum and compares the whole future argv and environment with the registered single agent. It writes scratch only under relay tmpfs. The historical pair was `10.98.98.1` on the root and `10.98.98.2` on the relay. New runs derive their own pair. [Previous physical source and overlay checks](rc2-published-readonly.txt)

The current packaged capable mode supports the configured MLO preference while the single-link fallback is active. The legacy relay needs the capable init and daemon plus a verified `parent_root_ip`; `parent_source_ip` may remain unset. A rendered worker still requires local ownership of the selected station profile, forwarding proof and an eligible alternate parent before it can move. The earlier physical RC1 session needed a short-lived owner marker to adopt the existing station. This renderer neither issues that marker nor grants a claim. The two-node deployment alone cannot demonstrate a third-node shortcut.

An OpenWrt 24.10.4 ARM64 guest ran the production renderer with the packaged init, genuine UCI, libubox and the real candidate's relay preflight. The fixture supplied the station-source lookup and registered agent snapshot. The rendered command and environment matched with MLO configured. A mismatched source and a changed MLO environment value each failed. This was a guest render; no new physical run or parent change was performed. [Reproducible fixture](../../../../tools/test-t2-parent-relay-render.sh)

## One-time adopted-profile authorization

An operator preparing a bounded relay handover can explicitly request one profile ownership marker while the installed agent is still running. The private stage must already contain the verified packaged init and candidate executable.

```sh
python3 tools/commission-parent-bindings.py -F ssh.conf --root-bin /usr/sbin/cameshd --issue-relay-proof /tmp/verified-relay-stage root-alias relay-alias
```

Issuance repeats the bilateral render and commissioning checks. Within the same relay boot and a 30-second observation window, the relay rechecks its source, recent status, daemon identity, current station interface and generation, SSID digest, BSSID, and active supplicant network. A successful request atomically publishes a mode-0600 file named `parent-owner` in the root-owned mode-0700 stage. A prior file, including an expired proof, prevents publication. Running the read-only renderer alone issues no proof.

A guarded handover can supply the returned path as `-parent-trial-owner-marker`. The daemon independently checks the marker's contents, ownership and age before acquiring control of the adopted supplicant profile. Interface teardown remains with its original owner. The 30 seconds limit acquisition. A separate watchdog controls the duration and rollback of any running handover.

The Linux root fixture exercised actual filesystem publication in private tmpfs. It verified the four-field marker and rejected changed interface generation, profile, daemon role, SSID, stale status, mismatched active profile, expired session, symlink and repeat issuance. These are software fixture results. [Regression](../../../../tools/test_commission_parent_bindings.py)

# Bounded OpenWrt root-controller trial

Build for the router with `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags='-s -w' ./tools/t2-parent-controller-trial`. This field tool expects the registered `wmeshd/instance1` root controller, the original `/usr/sbin/wmeshd` executable, the canonical commissioned admin file and existing fresh root status. It verifies the executable hashes supplied by the operator. Confirm the incumbent has run longer than its procd respawn threshold so the trial begins with a fresh restart budget. Use a separate management session to read service status.

```sh
/tmp/controller-trial -candidate /tmp/cameshd -old-sha256 "$VERIFIED_STOCK_SHA" \
  -new-sha256 "$VERIFIED_CANDIDATE_SHA" -seconds 45
```

The watchdog duration starts at arming and accepts 25–180 seconds. The command prints a unique trial directory and exits once a newly written status report confirms the candidate. The detached watchdog holds the trial lock and continues after the invoking shell disconnects. State and receipts are under the printed directory's `private/` subdirectory.

The guard pins the original executable with a read-only bind and installs a read-only shell launcher over its registered path. The launcher selects the candidate only for the literal original controller arguments with PID 1 as its parent. All other invocations execute the pinned legacy ELF. The candidate receives the original arguments plus `-protocol-v3-experimental -auto-parent-experimental -remote-parent-proof-experimental -parent-admin-stations-file /etc/wmeshd/admin-stations.json`. Existing procd configuration supplies its environment and restart policy.

At expiry, or when root creates `private/abort`, the watchdog checks mount ownership, detaches the launcher, verifies the original ELF, then signals the candidate through a pidfd after confirming its procd registration, inode, argv and start ticks. Procd restarts the stock executable. A newly written root status and original registration are required before detaching the private legacy pin and writing `private/restored`. Read `private/events` and `private/watchdog.log` if verification fails. The trial writes only under tmpfs and contains no persistent installation, service registration or boot modification.

## OpenWrt 24.10.4 ARM64 guest qualification

Guest ELF SHA-256 was `87db35fde08e24ecbafd4f0d267c639e6b84d87b98291759f45dbcf2cb04f35d`. The real procd test instance matched the T2 controller argv, environment names and 3600/5/5 respawn settings. The fixture used a real old controller ELF (`235419626005f56f921ef5d88b0e4c8897943c1c9f124782b498866f564cf36b`), a commissioned relay entry, and the real candidate ELF (`e67382ffa64f37f72dc8eec2f749c7b5047b607cd1652a28a8e41d78ede51631`).

| Case | Observed outcome |
| --- | --- |
| 32-second timeout | Watchdog armed 16:11:24.281 UTC before public bind at .306. Candidate PID 25226 produced fresh status by 16:11:30.033. The watchdog detached the launcher at 16:11:56.292, requested TERM at .309 and verified stock PID 25343 at 16:12:02.007. |
| Setup killed after stock TERM | Before candidate verification, the fixture killed the setup process. The watchdog detached the launcher within 0.074 s of the TERM request. One in-flight process failed identity verification and received no signal. Stock PID 25737 was subsequently verified. |
| Candidate exited during trial | Procd restarted candidate PID 25907 as PID 26135. A version query still executed the legacy ELF. On early abort the public launcher was detached before candidate TERM. Stock PID 26249, original registration and fresh status were verified. |

The guest checks found zero residual trial mounts and the original stock executable digest after the interrupted and respawn cases. Persistent storage and registration for the guest test fixture were removed after qualification.

## Bounded relay handover

The relay uses the same read-only launcher mount, pidfd supervision and router-local rollback. Supply the station, root IPv4 and source IPv4 previously verified by the relay future-init renderer. The default T2 relay profile requires its fifteen original environment settings, including MLO preference and its single-link fallback route. A single-only radio fixture can explicitly use `-relay-single-only`, which requires the MLO and route settings to be absent.

```sh
/tmp/controller-trial -candidate "$STAGE/cameshd" -old-sha256 "$STOCK_SHA" \
  -new-sha256 "$CI_SHA" -seconds 75 -relay-station "$STATION" \
  -relay-root-ip "$ROOT_IP" -relay-source-ip "$SOURCE_IP"
```

For explicit adoption of the current station profile, add `-relay-owner-marker "$STAGE/parent-owner"` immediately after independent commissioning. The guard verifies the proof's root-owned private location, freshness and four fields against the running supplicant. Both the guard and candidate validate the proof for their own operation. The guard never creates or refreshes it. The 30-second proof lifetime governs admission. The requested watchdog duration governs relay rollback.

Before either binary is accepted, the guard verifies the registered process and argv, full original procd registration, fresh status, relay's assigned live controller, selected single path, source-bound route, unchanged kernel station index and WPA3 association. It rejects a second agent process on the same mesh. The candidate receives the original agent argv plus exactly the future-init parent flags and any explicitly supplied proof path. Ordinary invocations of the registered binary still execute stock. A missing `private/restored` receipt means restoration has not been verified. If an independent radio owner changes the association, the guard preserves that owner's state and reports the mismatch.

### Eligibility on a relay with configured MLO

Check current MLD ownership before issuing the station marker or handing over the service. The production parent manager accepts the single path when the configured MLD master and every configured member interface are absent, with no live MLO handle, primary or active member. A residual interface or uncertain kernel readback prevents the profile claim. The relay renderer checks startup arguments and environment. It cannot establish ownership of another process's MLD. [Parent manager](../../cmd/wmeshd/parent_trial_manager_linux.go)

On 30 November 2026, relay .39 had an existing managed `wmbhmld0`, ifindex 34, wdev `0x100000002`, administratively up (`0x1403`), with carrier zero. Both expected member interfaces were absent. Its associated four-address single station `wmbhsta0`, ifindex 396, was on phy3. Both wifi2 and wifi3 advertised `mld-phy0`. There was no demonstrated cooperating owner that could reserve the MLD across an association change. An external owner could activate a member on the same PHY between the final readback and the single station's channel change. An operator proof for the single WPA network grants no exclusion over that radio. The deployment retained the stock relay and held the handover before issuing the marker. [Physical readbacks and decision](../../docs/validation/evidence/t2-root-parent-handover/parked-relay-mld/README.md)

The separate private MLO qualification path requires an explicit boot-bound provisioner receipt with two reserved member PHYs and a third, distinct, associated fallback PHY. It checks the kernel's complete MLD slave inventory and active global supplicant registrations. This is an isolated MLO test with its own entry point. The shared-phy T2 capture does not satisfy those requirements. [Isolated MLO verifier](../../internal/backhaul/mlo_private_trial_linux.go)

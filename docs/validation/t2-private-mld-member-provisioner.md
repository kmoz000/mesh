# Guarded private MLD member provisioner

`tools/t2-private-mld-members.sh` is an opt-in T2 hardware trial helper. It reserves two **down, disconnected** managed members `cml5` on phy2 and `cml6` on phy4 under the existing `wmbhmld0` parent. It never creates or deletes that parent, changes a channel, starts a supplicant, or sends a frame. It writes a root-owned 0600 `station.json` matching the private station trial receipt and maintains a 180 s monotonic watchdog. The watchdog writes `stop-station`, waits up to 10 s for a cooperating private station process to disconnect, and deletes only members whose ifindex, MAC, PHY, parent/slave relationship, type, down state, and lack of global supplicant ownership still match its recorded identities. A mismatch fails closed for manual diagnosis.

The helper refuses to arm if either name exists, the retained parent or 6 GHz fallback changes, the selected phy has a managed station, an AP on the selected phy has a different frequency, or the source-bound fallback ping fails. This is intentional: relay stock phy2 is 5580 MHz while root stock phy2 is 5745 MHz, so a matching private 5 GHz AP or a separate guarded CSA is a prerequisite before an actual association. The spare 6 GHz phy4 is 5955 MHz; the live management station is on distinct phy3 at 6595 MHz.

Run only after both router AP profiles and the deployment conditions are verified. The private key file must be root-owned 0600 under `/tmp`, contain exactly 64 hex characters and a newline, and remain outside the helper's stage. Example shape:

```sh
WMESH_MLD_STAGE=/tmp/camesh-private-mld-members sh tools/t2-private-mld-members.sh arm /tmp/PRIVATE/trial.sae camesh-trial-local 5580 02:xx:xx:xx:xx:xx 5955 06:xx:xx:xx:xx:xx
WMESH_MLD_STAGE=/tmp/camesh-private-mld-members sh /tmp/camesh-private-mld-members/guard check
WMESH_MLD_STAGE=/tmp/camesh-private-mld-members sh /tmp/camesh-private-mld-members/guard cleanup
```

The station command must use `-provisioner-stage /tmp/camesh-private-mld-members -spec /tmp/camesh-private-mld-members/station.json`, finish with at least 10 s before the provisioner deadline, and honor `stop-station`. Its private supplicant must exit before member cleanup. The provisioner reports identity/cleanup failure instead of touching a foreign interface. Its stage lives in tmpfs and disappears on reboot; the retained stock MLD parent is never removed.

Five disposable Linux/BusyBox mock tests pass in `tools/test_t2_private_mld_members.py`: arm/check/owned cleanup, watchdog cleanup, foreign-MAC replacement refusal, boot/owner revocation, and occupied-phy rejection. **No live MLD member was created by this implementation.** The earlier T2 MLO experiment documented a kernel crash when an MLD parent was deleted; this helper deliberately has no parent-delete operation. A process killed between a vendor `iw interface add` return and the subsequent identity recording could leave an unrecorded down member; the guard will not claim or delete that identity. This cut point must be addressed before a live rollout that requires unattended cleanup across arbitrary process kills.

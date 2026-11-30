# Guarded private MLD member provisioner

`tools/t2-private-mld-members.sh` is an opt-in T2 hardware trial helper. It reserves two **down, disconnected** managed members `cml5` on phy2 and `cml6` on phy4 under the existing `wmbhmld0` parent. It never creates or deletes that parent, changes a channel, starts a supplicant, or sends a frame. It writes a root-owned 0600 `station.json` matching the private station trial receipt and maintains a 180 s monotonic watchdog. The watchdog asks the cooperating station process to disconnect. A dedicated Linux holder owns both member VIFs through one nl80211 socket. Each creation includes the QSDK parent name and requests socket ownership. The holder records the kernel-assigned ifindex and MAC after checking the PHY, parent and reciprocal lower link. Native socket closure releases its VIFs even if the holder dies before publishing a receipt. The independent guard can stop a suspended holder using its pidfd after checking its private executable, working directory, PID and kernel start time.

Cleanup fences the creation lock, waits for both member names and lower links to disappear, and rechecks the retained parent's identity before publishing restored. An occupied name, including an unrecorded foreign replacement, prevents restoration from being reported. Cleanup does not issue a delete-by-name request.

The helper refuses to arm if either name exists, the retained parent or 6 GHz fallback changes, the selected phy has a managed station, an AP on the selected phy has a different frequency, or the source-bound fallback ping fails. This is intentional: relay stock phy2 is 5580 MHz while root stock phy2 is 5745 MHz, so a matching private 5 GHz AP or a separate guarded CSA is a prerequisite before an actual association. The spare 6 GHz phy4 is 5955 MHz; the live management station is on distinct phy3 at 6595 MHz.

Run only after both router AP profiles and the deployment conditions are verified. The private key file must be root-owned 0600 under `/tmp`, contain exactly 64 hex characters and a newline, and remain outside the helper's stage. Build the companion ELF for the router and place it beside the guard with root ownership and mode 0700. The default filename is t2-private-mld-hold.bin. WMESH_MLD_HOLDER can select a different private binary path.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -o t2-private-mld-hold.bin ./tools/t2-private-mld-hold
```

Example shape:

```sh
WMESH_MLD_STAGE=/tmp/camesh-private-mld-members sh tools/t2-private-mld-members.sh arm /tmp/PRIVATE/trial.sae camesh-trial-local 5580 02:xx:xx:xx:xx:xx 5955 06:xx:xx:xx:xx:xx
WMESH_MLD_STAGE=/tmp/camesh-private-mld-members sh /tmp/camesh-private-mld-members/guard check
WMESH_MLD_STAGE=/tmp/camesh-private-mld-members sh /tmp/camesh-private-mld-members/guard cleanup
```

The station command must use `-provisioner-stage /tmp/camesh-private-mld-members -spec /tmp/camesh-private-mld-members/station.json`, finish with at least 10 s before the provisioner deadline, and honor `stop-station`. Its private supplicant must exit before member cleanup. The provisioner reports identity/cleanup failure instead of touching a foreign interface. Its stage lives in tmpfs and disappears on reboot; the retained stock MLD parent is never removed.

## Kernel ABI and validation

The QSDK stock iw binary in the archived T2 image has SHA-256 5d0fc3982d12c3927325ce24e7c5c9312a9ac3eff4bc3af2249ba0696ce7b8be. Capturing its unsent NEW_INTERFACE message on ARM64 showed wiphy attribute 1, interface name 4, station type 5 and attribute 352 containing the NUL-terminated string wmbhmld0. The holder accepts this iw ABI and adds standard socket-owner attribute 204. Other iw versions require separate qualification.

On the OpenWrt ARM64 Linux 6.6.110 guest, the same NEW request created an ordinary hwsim station without an MLD master. The production guard requires both parent links and would reject that result. In the separate kernel lifetime regression, killing the socket holder before recording its member receipt removed the VIF while an independent retained interface survived. In a repeated case the original VIF was first replaced with an independently owned same-name station. After SIGKILL that replacement remained on its own ifindex. Six BusyBox/Linux guard tests covered normal operation, timeout, changed boot/owner, occupied PHY, changed recorded identity and an unrecorded foreign interface preventing a restored receipt.

The QSDK-specific parent attachment and socket-loss behavior of a real QSDK MLD member still need a hardware measurement. This result covers the guarded private provisioner and kernel lifetime primitive. It supplies no MLO association, throughput or surviving-link performance measurement.

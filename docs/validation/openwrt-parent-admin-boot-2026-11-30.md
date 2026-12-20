# Durable parent mapping across OpenWrt boots

Commit `6d2bd21` was installed into a **separate** OpenWrt 24.10.4 ARM64 QEMU guest made by decompressing the cached pristine rootfs image. It used its own writable image and localhost SSH port 2223. The previously running port 2222 guest and both T2 routers were untouched. The shipped `/etc/config/wmesh` and `/etc/init.d/wmeshd` were installed with a cross-built daemon. The root had a root-owned `0700` `/etc/wmeshd` directory, a `0600` agent keystore, and a `0600` `wmesh.admin-stations.v1` mapping for that authorized agent. The root role, network ID, root NodeID, mapping path, and `enabled=1` were set with UCI; normal `/etc/init.d/wmeshd enable` and `start` registered the service with procd.

| Observation | Kernel boot ID | procd state | Actual process arguments |
|---|---|---|---|
| First boot after provisioning | `0df2d583-0a92-4fa2-88ad-11e8ddb5bb22` | running, PID 3126 | v3, admin mapping, auto parent, remote parent proof |
| First reboot, unchanged files | `632318f9-c9da-4090-81ee-70488b11b027` | running, PID 2691 | same guarded arguments |
| Agent removed from keystore; normal service restart | same second boot | running, PID 3063 | no v3 or parent actor flags |
| Second reboot with revoked agent | `2f8e63be-9881-4ff8-ba67-a2e95ae613a1` | running, PID 2689 | no v3 or parent actor flags |

The installed binary, init script, UCI config and durable mapping SHA-256 values stayed identical across all four observations. The keystore hash changed only when the mapped agent was removed. The read-only `parent-capable root` command then rejected the mapping because its NodeID was no longer authorized. The service continued in legacy mode both after restart and after a subsequent real kernel reboot. [First boot](evidence/openwrt-parent-admin-boot-2026-11-30/boot1.txt) · [second boot](evidence/openwrt-parent-admin-boot-2026-11-30/boot2.txt) · [revocation and restart](evidence/openwrt-parent-admin-boot-2026-11-30/revoked.txt) · [third boot](evidence/openwrt-parent-admin-boot-2026-11-30/boot3-revoked.txt). Run `python3 tools/vlab/verify-parent-admin-boots.py docs/validation/evidence/openwrt-parent-admin-boot-2026-11-30` to verify the preserved receipts.

## Reproduction

On an ARM64 host with QEMU, use a new directory and a free SSH port distinct from the existing vlab. Decompress `build/vlab/openwrt-24.10.4-armsr-armv8-generic-ext4-rootfs.img.gz` to that directory's `disk.img`, then boot it with the matching cached kernel, `-M virt,accel=hvf -cpu host -smp 2 -m 512`, `-append 'root=/dev/vda rootwait console=ttyAMA0'`, `-drive file=DIR/disk.img,format=raw,if=virtio`, and a user netdev `hostfwd=tcp:127.0.0.1:PORT-192.168.1.1:22`. This trial used port 2223. Build `GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o cameshd ./cmd/wmeshd` and stream it to guest `/usr/sbin/cameshd`. Stream `install/files/etc/init.d/wmeshd` and `install/files/etc/config/wmesh` to their matching guest paths.

Inside the guest, create `/etc/wmeshd` mode `0700`; create a root-owned mode `0600` `/etc/wmeshd/agents.txt` containing `a0000000000000000000000000000002 1` followed by 64 hex characters of a disposable test control key. Create `/etc/wmeshd/admin-stations.json` mode `0600` with:

```json
{"schema":"wmesh.admin-stations.v1","network_id":"574d534801020304","root_id":"c0000000000000000000000000000001","stations":[{"node_id":"a0000000000000000000000000000002","station_mac":"02:00:00:00:00:02"}]}
```

Set `wmesh.global.role=root`, `id=c0000000000000000000000000000001`, `net=574d534801020304`, `parent_admin_station_bindings=/etc/wmeshd/admin-stations.json`, and `enabled=1` through `uci set`, then `uci commit wmesh` and run `/etc/init.d/wmeshd enable && /etc/init.d/wmeshd start`. On each boot, record `/proc/sys/kernel/random/boot_id`, `ubus call service list '{"name":"wmeshd"}'`, the process `/proc/PID/cmdline`, and SHA-256 values of the five installed files. Reboot and repeat. Then empty only `/etc/wmeshd/agents.txt`, run `/etc/init.d/wmeshd restart`, record the fallback, reboot again, and record it once more. Power off and delete **only the new guest's** writable image afterward.

This verifies reboot-safe **startup gating** and revocation. No AP, station, alternate parent, or live packet switch was present in this guest; the existing exact AP proof, service and rollback gates remain separately tested.


## Revoking one relay in a multi-node mesh

On a three-node OpenWrt radio simulation, the root had a valid administrative station mapping for the active leaf and a stale mapping for a different node whose key was absent. The published v0.2.0-rc.1 root refused that complete file. The updated root checks the entire mapping for duplicate identities and MAC addresses, then keeps only currently authorized relays. If no authorized mapping remains, capability admission still fails.

With the same mapping and keystore, the updated controller issued a parent switch to the enrolled leaf. The leaf joined the direct root AP and the controller reconciled the move against independent target authorization. Seventy-four of 80 source-bound probes returned across the transition, with a maximum 438.9 ms reply gap. This was a simulated Wi-Fi path on ARM64 OpenWrt. Reproduce with `python3 tools/vlab/vlab.py parent-partial-revocation --json result.json`. [Controller decision, kernel-boot identity, operation journal and probe result](evidence/openwrt-parent-partial-revocation/result.json)

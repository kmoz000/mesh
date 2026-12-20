# MLO guard probe process cleanup on root T2

On 29 November 2026, the root T2 at 10.255.255.38 ran the ARM64 Linux process-group helper from commit `7ba9001c19e70be59c37be41e9862230f836b422`. Go 1.27.3 built it with `CGO_ENABLED=0`. The SHA-256 digest on the router matched the staged executable, `fe39405a75ebfcf7da2976e8b334ee6452d238bb5f85896da823524572f420b4`. The kernel reported Linux 5.4.213 aarch64. Boot ID `f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35` matched before and after the test.

Each test shell launched a worker that inherited the shell’s process group. The worker recorded its PID, slept four seconds and attempted to write a marker. The parent waited for the PID file before exiting or continuing to sleep. An unguarded control worker wrote its marker. Both guarded runs used the bridge guard's 2,000 ms timeout.

| Parent behavior | Runner result | Elapsed from router uptime | Worker after five-second observation |
| --- | --- | --- | --- |
| Exited successfully after worker startup | Exit 0 | 1.01 s | PID 6226 absent, marker absent |
| Kept running past deadline | Exit 1, command timed out | 2.01 s | PID 6253 absent, marker absent |

The staging directory lived on verified tmpfs and was absent after cleanup. This qualifies the helper's same-process-group cleanup for these two target cases. MLO bridge attachment, independent forwarding fallback and link survival require separate radio and traffic measurements.

## Installer rehearsal on the root T2

The same target executed the unmodified installer from `7ba9001` through install, file verification and removal inside a private tmpfs chroot. Preflight showed 722,208 KiB available on tmpfs and 17,116 KiB on overlay. The installation paths were vacant. The target provides BusyBox chroot. Its shell had no unshare command and the host mount tree included a shared mount. An independent 120-second cleanup process covered SSH loss from the start of transfer. The test also removed the stage on exit.

The first two attempts established that the chroot required an output sink at `/dev/null` and that tmpfs denied access to a device node there. The successful rehearsal used a private regular file for the installer's output redirections. Before and after that run, root's ICMP socket bound to `10.98.98.1` and `br-lan` received 10 of 10 replies at 100 ms intervals from `10.98.98.2`. Each one-second trace passed its scheduling check inside the actual two-second runner deadline. Route, neighbor and bridge FDB readback placed the relay on `wmbh0` in both checks.

| Target readback | SHA-256 |
| --- | --- |
| Installer input | `d4afa939a147644c3917177d8495104a6bf3dc28fc28f26dc60f8b6cf5de11fc` |
| Installed guard | `aa73be27652873df278c8a924df0f96f0cf254b75ec5ace6c85678d1d1941aab` |
| Installed runner | `fe39405a75ebfcf7da2976e8b334ee6452d238bb5f85896da823524572f420b4` |
| Installed boot hook | `7bb726ab1ff410a63448e66b8e5674a540888c21ea609fabb07e1c8e3d735279` |

All three installed hashes matched their transferred inputs. The chroot manifest was root-owned mode 0600, its three executables were root-owned mode 0700, and its enabled symlink targeted `../init.d/mlo-parent-bridge-restore`. Removal cleared the chroot paths, and the harness verified deletion of the stage. Live boot ID, production PID 1632 and its executable, daemon hash, init script hash and unbridged MLD parent matched the preflight. The rehearsal covers QSDK userspace installation and removal. Boot-hook execution, forwarding during a real parent attachment and MLO link-loss survival remain outstanding.

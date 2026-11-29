# Executable replacement with one QSDK procd registration

Root T2, Linux 5.4.213 aarch64, boot `f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35`. The test registered a uniquely named temporary service with one command, a private copy of BusyBox sleep and argument 300. Both the executable path and the alternative Go sleep fixture were in a mode-0700 tmpfs directory. The registration specified one environment variable and procd respawn threshold 3600, timeout 1 and retry count 5.

The [diagnostic](../../tools/t2-procd-bind-diagnostic.sh) mounted the alternate executable over the private command path, signaled the identified original process, and waited for procd to respawn. It detached that single file mount, signaled the identified replacement and waited for a second respawn. The diagnostic hashed each running executable through procfs and compared the complete command, environment and respawn records from verbose ubus readback.

| Phase | procd PID | Kernel start ticks | Running executable SHA-256 |
| --- | ---: | ---: | --- |
| Original | 5551 | 30052121 | `f51ba4f5edcac581362774aee2fba2952e1544ef7401fbc8fca8ecfe9524a9f9` |
| Alternative | 5626 | 30052230 | `9f276db9ee9060247c82c5d3bee0ba0a609be9f439223b3fe68ede132ea587b2` |
| Restored | 5709 | 30052343 | `f51ba4f5edcac581362774aee2fba2952e1544ef7401fbc8fca8ecfe9524a9f9` |

All three snapshots had the same registration digest, `f8eb3fdd0cacb3d3fac7f8c40b1f7555552e81d6ef983742f79341cf868fe1b1`. One initial service set and one final service delete were issued, with no registration request during either executable transition. The first attempt had exposed EBUSY on ordinary unmount. Lazy unmount restored path visibility on QSDK; during the transition procfs rendered the still-running executable path as a slash. The diagnostic therefore checks the running executable's device/inode against the recorded private inode.

A separate run exited the controlling SSH operation while replacement PID 6542 was active. Its independent router-local timer deleted the disposable service, detached the mount and confirmed the original file hash. A later SSH connection found an empty service record, no file mount and no PID 6542. The boot ID and production wmeshd PID 1632 matched preflight. This verifies exe substitution on an inert service. A production daemon still needs compatible startup arguments, service state, throughput and recovery checks, plus a rollback that keeps its service running.

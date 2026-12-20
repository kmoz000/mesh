# RC2 mixed root-station binding preflight on T2

The publicly released ARM64 executable printed `cameshd v0.2.0-rc.2` on the physical root. Its read-only `parent-capable root` command accepted the mixed mapping containing the real enrolled relay and a synthetic unenrolled ID. The real-only mapping also passed. The synthetic-only mapping exited 1 with `controller: no authorized administrative station bindings`.

| Private root-owned binding | Enrolled entries | Unenrolled entries | Exit code |
| --- | ---: | ---: | ---: |
| Mixed | 1 | 1 | 0 |
| Real only | 1 | 0 | 0 |
| Synthetic only | 0 | 1 | 1 |

The root read its existing agent keystore. The real relay ID matched one enrolled key. The synthetic ID matched none, and the synthetic MAC was absent from root interfaces, bridge FDB and associated stations. The keystore remained byte-identical. The running controller PID 5242, installed binary, persistent configurations, protected wireless association and Ethernet management were preserved. The temporary files, including all three binding maps and the RC2 executable, were removed.

The downloaded archive's SHA256 matched the public checksum manifest and the GitHub release asset digest. The local extracted executable and the executable read back on the router had matching SHA256 values. [Public RC2 release](https://github.com/kmoz000/mesh/releases/tag/v0.2.0-rc.2), [digests](asset), [router readback](readback), [cleanup](cleanup).

All three commands used the same arguments, except for the binding file supplied to `-admin-bindings`. Network was `0011223344556677`, root NodeID was `38000000000000000000000000000038` and `-agents` referred to the incumbent `/etc/wmeshd/agents.txt`. Each temporary map was a mode-0600 regular file in a root-owned mode-0700 directory. This was a read-only provisioning check. The proposed physical MLO-configured service takeover was canceled before activation because ownership of the inactive MLO master could not be established.

# Published RC4 physical wired service failover

The published ARM64 agent completed one TCP-only wired fault and automatic return on the same two T2s and guarded fixture as the [development build](../README.md). The exact HTTP body reached the moving source on initial Ethernet, the existing Wi-Fi station, and restored Ethernet. Ethernet carrier stayed up and a freshly resolved wired neighbour replied during the fault. The private wired gateway dropped four TCP packets. Both routers restored their baseline, preserved their installed daemons and removed the trial state. [Observations and cleanup](observations.txt)

| Interval | Published RC4 | Development build |
| --- | ---: | ---: |
| Wired fault to verified Wi-Fi service | 1.431–2.516 s | Clock bracket unavailable |
| Third failed TCP check to verified Wi-Fi service | 573 ms | 608 ms |
| Wired rule removal to verified Ethernet service | 3.842–4.942 s | Clock bracket unavailable |

The relay sampled its own clock immediately before and after each synchronous root firewall operation. Subtracting those timestamps from the relay agent's verification timestamp gives the upper and lower bounds. The bounds are rounded outward; they include the uncertainty of the SSH commands. The root measured a 4.40 s gap between installing and removing the private drop rule. Each build contributed one run. [Timing values](intervals.json)

The relay verified executable SHA-256 `b56d4b3f7843f5d1665c8ee536b504882826ec9be9eb8a5fd699760a39812657` and printed `cameshd v0.2.0-rc.4`. The public ARM64 archive SHA-256 was `7371374e9dd2cdafcb0f94590a810e58cdc7218ca024a0d764982744c2257eb4`, matching the release checksums for tag commit `9ab4a332b29c5a7a5ae829de4afb0b3ebd6357aa`. [RC4 release](https://github.com/kmoz000/mesh/releases/tag/v0.2.0-rc.4)

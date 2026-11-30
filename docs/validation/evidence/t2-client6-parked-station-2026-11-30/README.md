# 6 GHz client admission during a guarded relay handoff

The root AP stayed at 6595 MHz with 160 MHz bandwidth. Before the handoff it authorized the incumbent SAE/PMF peer `00:03:7f:12:1b:1b`. The proposed independent client address was `06:03:7f:12:1b:1b`. Relay control used authenticated wired SSH from 192.168.24.250 to 192.168.24.252. Root control used an independent management session.

In the first attempt, stopping the managed relay service immediately removed its station interface (wmbhsta0, ifindex 121). The guard restored the service, which created ifindex 305 with its original MAC. The root AP again reported the original peer AUTHORIZED and MFP. The relay's source-bound recovery ping succeeded in 1.667 ms. The original boot and root wireless configuration digest matched, and the temporary root IP and listeners were removed. The proposed separate client never associated and no benchmark traffic ran during this attempt.

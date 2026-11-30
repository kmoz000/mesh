# Production four-address formation on OpenWrt simulated radios

Three ordinary cameshd agents formed persistent SAE/PMF/WDS stations on the
[split-band four-role fixture](../hwsim-split-uplink-parents/README.md).
Both parent stations and the leaf remained usable after their creation
netlink sockets closed. The controller recorded one backhaul edge per agent,
reconciled the leaf move from A to B, and the root learned the leaf on
`wmbh1.sta1` after previously learning it on `wmbh0.sta1`.
[Controller before](C/before.json) · [Controller after](C/after.json) · [Radio layout](radio-layout) · [FDB before](fdb-before) · [FDB after](fdb-after)

The source/device-bound stream returned **889 of 900** probes in 45 seconds.
All 11 missed probes were consecutive, representing 550 ms of 50 ms sample
slots. There were zero scheduler misses. Five additional post-handoff probes
all returned. The leaf measured download/upload TCP connect times of
14.003/13.023 ms on A and 0.756/0.441 ms on B.
[Probe trace](continuity.json.gz) · [Phase boundaries](probe-phases) · [Daemon and probe output](run.txt)

The tested Linux ARM64 daemon SHA-256 was
`c85e70b6736dfc22a31a6557f43db0e1b3d44390f32e4d07732a0a976430a5f4`.
It was built from the working tree subsequently committed as `0e3f8558`.
The embedded Go VCS metadata records base `0b0e2070` with local edits.

A separate test created an ordinary, initially three-address station on an
isolated hwsim PHY, obtained an explicit four-address OFF readback, issued
one SET, and verified ON. After the creating socket closed, a second create
using the same name failed and the original station retained its ifindex
and MAC. `TestHwsimPersistentFourAddrTransition` passed in 0.12 s on
Linux ARM64, test ELF SHA-256
`476f2e6ada2287d9e066b25130d34065fc3b79d4851a4571b4db9097c7aee99b`.
The simulation exercises the production station path. QSDK hardware evidence
for an explicit SET on a DOWN socket-owned station is a separate experiment.

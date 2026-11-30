# Managed FT-SAE native roam, isolated hwsim (2026-11-30)

The OpenWrt Linux 6.6.110 guest ran three hwsim radios in separate root AP,
relay AP and client namespaces. Both APs used one FT-SAE-only ESS, PMF required,
and mobility domain `4d53`. An independent bridge joined the AP namespaces.
The client started on root, with a single unpinned FT-SAE-only network and a
source-bound route to `198.18.40.1`.

The cross-built production `cameshd managed-roam` binary (SHA-256
`355e6a8dbf83ec6fe665cd5f1ce22d08179dadcd30527377f3be1940a820a5ef`)
was armed before root issued a target-specific BTM. The installed guest
supplicant does not expose the DEBUG selection line, so the command used only
its new **read-only native-target completion** path. It printed `native
protected target reached without recovery`; no recovery disconnect or BSSID
pin was requested. The AP recorded BTM status 0 at uptime 84523870 ms and the
target AP recorded FT association at 84524140 ms. Final station state was
`COMPLETED`, `FT-SAE`, `pmf=2`, target BSSID `02:00:00:00:01:00`; the target AP
showed `[AUTHORIZED][MFP]`. The profile BSSID readback remained `FAIL`
(unpinned). The source-bound route and a final payload ping succeeded.

Continuous ICMP at 50 ms pacing returned 178 of 180 probes. Two adjacent
scheduled probes were lost (100 ms); the returned RTT distribution had p95
673.5 ms and maximum 1078.9 ms in this shared VM. This demonstrates protected
association and continued service with a bounded observed loss run. It does
**not** qualify low latency, nor does it validate T2/QSDK client roaming.

`raw.tgz` contains the CLI/BTM replies, AP events, BSS security records,
station and AP readbacks, route, and every probe sample. `trial.sh` is the
exact one-way campaign script. Only the disposable VM was changed; the fixture
was removed after capture.

# Recovery when the selected standby also loses forwarding

Two clean OpenWrt ARM64 hwsim runs started the normal agent with the same preprovisioned service address and host route selected on a WPA3 standby. Both that source and the independent source on the Wi-Fi 7 primary returned HTTP 200 before the fault. A peer-side packet filter dropped only TCP to the service from the standby station MAC. The independent primary still returned HTTP 200.

The [published RC3](a-cadence.log) kept the service on the failed standby for the 15-second run and the final TCP request timed out. The [revised worker](change-worker.log) confirmed three clean standby failures, checked independent primary service and moved the route back. It logged verified restoration 5.43 seconds after its first standby failure log. The dedicated source returned HTTP 200 at the final check. The unrelated management default and its 3/3 pings survived each run. The stderr TCP timeout from the deliberate standby precheck is appended to each log after stdout.

Run the [fixture](../../../../tools/vlab/service-standby-outage.sh) after `mlo-service-fallback.sh up-host` in the disposable simulator. The station identities and both radio associations were intact. This comparison covers unavailable service on an associated standby with a working primary and independent return source. It does not establish recovery from a missing standby netdev or a physical RF fault.

The published RC3 binary SHA-256 was `3aa7d136312835bb674fd152bd1557e89069c15bcbff365cc0b5297d09d1b7e5`. The working-tree binary with the return change had SHA-256 `1435f033e0e366bf6668260612794a6c95564180fa901123166edbc580b6ae57`.

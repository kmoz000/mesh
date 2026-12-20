# T2 service-host route regression in private network namespaces

The supplied ARM64 route runner and shell fixture passed on physical T2 root .38 with its installed QSDK Linux 5.4 kernel and iproute2 5.0.0. The fixture moved the client source address and service host route from virtual `mld0` to `sta0` and back to `mld0`. All six service pings succeeded. The independent source-policy probes and management pings also succeeded at each applicable phase.

The runner refused to move when another route depended on the source subnet. It also refused to adopt competing routes to the same service destination. The fixture checked address and route retention after both refusals and exited 0. [Exact output](output), [binary and script digests](digests).

The workload ran inside two disposable network namespaces with veth pairs. The before and after host snapshots are byte-identical, covering the default route, daemon PIDs, radio interface identities and channels, PMF authorization, configuration hashes, kernel boot and namespace inventory. Both namespaces and the temporary executable stage were removed. [Before](before), [after](after), [cleanup](cleanup).

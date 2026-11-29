# T2 relay parent route readback, 29 November 2026 UTC

Read-only inspection of relay `10.255.255.39` showed that its current
backhaul source `10.98.98.2` reaches root `10.98.98.1` directly through
station interface `wmbhsta0`:

```text
ip -4 route get 10.98.98.1 from 10.98.98.2
10.98.98.1 from 10.98.98.2 dev wmbhsta0 uid 0
    cache

ip -4 neigh show to 10.98.98.1
10.98.98.1 dev wmbhsta0 lladdr e0:5d:54:4b:e6:d1 STALE
```

`/sys/class/net/wmbhsta0/master` did not exist. `bridge link show` listed
`ath3` under `br-lan`, but not `wmbhsta0`. The current T2 backhaul is an L3
station, not a bridge port. This is a read-only topology observation, not a
parent-switch or forwarding fault trial.

The old `LinuxParentForwardVerifier` accepted only a `src` token from
`ip route get`. This QSDK build emits `from` for the explicitly supplied
source address, so the verifier rejected the actual direct route. It now
accepts exact `from` or `src`, requires the requested destination and exact
station device, and rejects conflicting or repeated source tokens. The
source-bound ping remains the independent forwarding check.

Bridge routes still fail closed. A route through `br-lan`, a successful ping,
and interface counters do not identify which bridge port carried the packet.
The installed profile provides no bridged backhaul trial on which to qualify
an FDB, neighbor and per-port counter method. No bridged trial is enabled by
this parser fix; a separate hardware-qualified per-port proof is required.

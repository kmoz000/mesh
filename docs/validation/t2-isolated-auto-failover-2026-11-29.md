# Isolated automatic wired → radio → wired trial on two T2s

On 29 November 2026 UTC, the root and relay ran a bounded automatic
source-policy trial using the already qualified test endpoints
`198.18.254.1` (root) and `198.18.254.2` (relay). Their main routing
tables, default routes, radio settings, `eth0` carrier and production
daemon stayed in place. A separate relay source `198.18.254.3` and
table 2027 pinned a wired health probe to the root test endpoint while
table 2026 carried the primary test flow. The router-local guard armed
two 180-second rollback watchers on each router before adding addresses,
rules or routes.

The fault was two exact `iptables OUTPUT` DROP rules on **relay eth0
only**: TCP port 5201 from test sources `.2` and `.3` to root test
destination `.1`. It did not change carrier, block normal Ethernet
SSH, touch other sources or change any production route. When two
consecutive pinned wired-health probes failed, the host controller
switched the primary test route on both routers to the existing radio
path (root `br-lan`, relay `wmbhsta0`). It removed the fault after
three seconds on radio, then restored the two wired test routes after
four consecutive healthy wired samples. The four-sample restore rule
follows the deterministic policy in `internal/uplink/manager.go`;
the production bridge manager itself was not used because it owns
bridge ports and carrier state, not source-policy routes.

A relay process made **350 source-bound TCP connects at 100 ms
intervals** to the root's existing port-5201 listener, with an 80 ms
connect timeout. The interruption is the time between the first failed
connect and the next successful connect in that stream, with about
100 ms sampling resolution. It measures TCP setup availability for one
test flow, not ICMP packet loss, application throughput or client
traffic.

| Guarded run | Path selection | TCP connects | Longest interruption | ≤5 s target |
| --- | --- | ---: | ---: | --- |
| [Fresh SSH per command](evidence/t2-policy-auto-failover-2026-11-29.json) | Wired → radio → wired | 258/350 | 9.200 s | **Fail** |
| [Verified SSH control sockets](evidence/t2-policy-auto-failover-mux-2026-11-29.json) | Wired → radio → wired | 327/350 | 2.300 s | **Pass** |

Both runs showed one contiguous outage caused by the scoped wired
test-flow fault and subsequent recovery. In the second run, the first
failed stream attempt was at 2.501 s and the next success at 4.800 s.
No further failed connects occurred during the radio period or wired
restoration. The first run failed the 5-second target because each
fresh host SSH command took roughly two seconds; it is retained in
full rather than omitted from the result. The second run used
pre-existing authenticated SSH control sockets and had subsecond
controller calls. These are controller transport measurements as well
as path measurements; they do not establish production daemon timing.

Each JSON record has separate `qualification.functional_path_selection`
and `qualification.interruption_target_met` fields. The script's
earlier generic `automatic_test_path_failover_pass` value is retained
as `original_script_result`; the reviewed result distinguishes
functional path selection from the interruption target.

Both guards cleaned the fault rules, test `/32` addresses, policy
rules and tables. Complete before/after router snapshots in both
records are equal. A final read-only check found no test address,
priority-12025/12026 rule, table-2026/2027 route, `wm-` fault rule
or token directory on either T2; both boot IDs were unchanged and
both `eth0` carriers were 1.

The staged probe is built with
`CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o build/t2-policy-connect-arm64 ./tools/t2-policy-connect`.
`tools/t2-policy-auto-trial.py` accepts optional `--root-socket` and
`--relay-socket` paths for authenticated SSH control sockets. The
probe binary and all router-side trial files live in token-scoped
`/tmp` directories.

This demonstrates automatic selection and recovery for an **isolated
injected test-flow loss**. It does not demonstrate physical cable loss,
automatic production uplink failover, client forwarding, or the
production `routefailover.Manager` on a wired target. That manager
still needs a wired target, source-policy route ownership and a
production-path health trigger before these timings can support a
stable wired-failover claim.

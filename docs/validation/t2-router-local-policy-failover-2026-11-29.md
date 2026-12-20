# Router-local isolated wired → radio → wired failover, 29 November 2026

Two static ARM64 test controllers ran **on the T2 routers**, rather than
on the SSH host. Each sampled its own source-bound, wired-pinned TCP
health path every 500 ms. Two consecutive failures switched only that
router's test-flow table-2026 route to radio; four consecutive successes
restored wired. This uses the deterministic four-sample restoration
policy of `internal/uplink/manager.go`, but does not invoke that
bridge-port manager. The production daemon and default routes were
unchanged.

The relay stream used `198.18.254.2 → 198.18.254.1:5201`; the root
stream used the reverse 5-tuple. Both made 600 TCP connect attempts at
100 ms intervals with an 80 ms timeout. Separate health sources
`198.18.254.3` (relay) and `.4` (root) had table-2027 routes pinned
to Ethernet. The host applied and removed three ~4-second faults, but
made **no health or route decision**. Each fault was two exact
`iptables OUTPUT` rules per router dropping only these synthetic
primary and health sources to the peer synthetic destination, TCP port
5201, over `eth0`. No carrier, production interface, firewall policy
for normal addresses, radio setting, or main/default route was changed
by this trial.

| Stream | Cycle 1 interruption | Cycle 2 | Cycle 3 | Longest | ≤5 s target |
| --- | ---: | ---: | ---: | ---: | --- |
| Root → relay | 0.900 s | 0.700 s | 1.000 s | **1.000 s** | Pass |
| Relay → root | 0.799 s | 1.101 s | 0.901 s | **1.101 s** | Pass |

Each controller's own JSONL record has exactly three `radio` and
three `wired` actions. Root TCP setup succeeded in 574/600 attempts;
relay succeeded in 572/600. Every failure belonged to one of the
three fault/recovery windows. The interruption is measured from the
first failed connect to the next successful connect, so its resolution
is about 100 ms. The test proves bounded TCP connect availability for
these flows; it is not an ICMP packet-loss or application throughput
measurement. [Full machine evidence](evidence/t2-policy-local-controller-v2-2026-11-29.json)
contains all 1,200 connect samples, 260 local health samples, action
times, initial route readbacks, and before/after snapshots. Each
successful switch command also verified the selected route through
`ip route get` before the controller recorded its action.

The evidence deliberately retains `result=failed_postcheck`. Root's
all-main-table comparison observed an unrelated
`198.18.88.0/30 dev crb6f70ae98` route created by the concurrent
authorized BSS trial. This was not a policy-path artifact. The
`qualification.per_direction` fields separately record the three
completed local route cycles and both ≤5-second timing passes.
The other trial's owner independently confirmed that the
`198.18.88.*` route, address and disposable interfaces were
subsequently removed.

The policy-path guard cleaned its own test addresses, rules, routes
and fault rules. A final read-only check on **both** routers found no
`198.18.254.*` address, priority-12025/12026 rule, table-2026/2027
route, `wm-` fault rule or token directory. Both default routes still
used `eth0`, both `eth0` carriers were 1, and boot IDs were unchanged.

A [first setup attempt](evidence/t2-policy-local-controller-2026-11-29.json)
failed before either guard armed because opening a fresh SSH master
hit intermittent password rejection. It created no policy or fault
state and removed its staged tmpfs files. The completed run used
preverified SSH control sockets only for staging and fault toggles;
all health decisions and route changes were router-local.

The reproducible tools are `tools/t2-policy-path-guard.sh`,
`tools/t2-policy-connect`, `tools/t2-policy-local-controller`,
and `tools/t2-policy-local-trial.py`. Build the static probes with
`CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath
-ldflags='-s -w'` into the paths expected by the host tool. Two
180-second router-local watchdogs per T2 provide rollback after host
loss; all staged router files are token-scoped in tmpfs.

This qualifies **router-local automatic selection for an isolated
injected test-flow failure**. It does not demonstrate cable-loss
detection, physical client traffic, production bridge failover or
`routefailover.Manager` ownership of a wired target. Production
wired failover still needs a real service health trigger and
integration with production route ownership before release claims
can be broadened.

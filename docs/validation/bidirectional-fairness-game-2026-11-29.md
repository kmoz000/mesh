# Bidirectional backhaul fairness game, 29 November 2026

`internal/fairness.Controller` is a deterministic, actuator-free policy
candidate. It accepts source-bound, fresh per-direction demand, goodput,
separate-direction capacity, baseline/current RTT, loss and exact path identity.
It never infers capacity from channel width, PHY rate, MLO presence, radio
count or a device model. Missing evidence, a path/capacity change or a bad
measurement requests removal of its own cap. A caller would still need an
independently qualified interface-owner guard and rollback actuator.

The controller waits for three consecutive epochs of simultaneous demand,
normalized direction imbalance, under-served reverse demand and RTT/loss
pressure. It caps one dominant egress direction at a rate derived from current
aggregate goodput and separately measured capacities, with a maximum 25%
first step. It may tighten only after another measurement. It removes the cap
after one-way demand, stale evidence or path drift and rolls back for a >10%
aggregate goodput drop, >20% RTT increase or >2 percentage point loss increase.
The percentage margins are generic stability settings and need calibration;
they are not fixed router capabilities or claimed performance limits.

Run `go run ./tools/fairness-game -epochs 10000 -trace` for a JSONL trace and
summary. Synthetic scenario parameters include `-up-capacity`,
`-down-capacity`, `-shared-capacity` and `-bias-pct`. The toy medium assigns a
configurable unpaced share under simultaneous overload and lets the reverse
direction use capacity freed by a cap. It does not model QSDK scheduling,
802.11 airtime, retransmissions, TCP congestion control, clients or RF.

The default 10,000-epoch synthetic game uses 1/1 Gbit/s separate-direction
capacity, 1.2 Gbit/s aggregate contention capacity, and an artificial 85/15
unpaced share. Across 6,000 bidirectional epochs, mean weak-direction goodput
was 200.0 Mbit/s uncapped and 599.8 Mbit/s with the policy; mean aggregate
goodput stayed 1.2 Gbit/s. The cap persisted for one transition epoch after
demand became one-way, then was removed. A 300/450 Mbit/s scenario with
480 Mbit/s shared capacity improved mean weak-direction goodput from 180.0 to
224.8 Mbit/s, again with unchanged synthetic aggregate. These figures are
outputs of the stated toy medium, not
measured Wi-Fi rates or a field accuracy claim.

`go test ./internal/fairness -count=1` covers hold-down, capacity scaling,
one-way traffic, unproven congestion, missing source proof, path/capacity
changes, aggregate/RTT/loss rollback, a 40-epoch game, and 10,000 seeded
adversarial epochs. A live policy remains **disabled**. The T2 relay-only TBF
diagnostic showed that Linux `tc` intercepted traffic and redistributed one
short run; its original `noqueue` was restored. The QSDK PTMP airtime-weight
readback is not available on this pair, and the native TDMA toggle returned
EIO. These constraints require an explicit, guarded Linux qdisc hardware
qualification before this planner could control real client traffic.

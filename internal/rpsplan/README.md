# Receive steering diagnostic

`cameshd radio rps-plan -window 6s INTERFACE` reads three live snapshots at
the start, midpoint and end of a 4–12 second window. Run it while independent
traffic is active. It never writes `rps_cpus` or any other device setting.

A candidate requires the same online CPU to be at least 85% busy and 75% in
softirq in both half-windows, with concentrated softnet work and NET_RX events.
The named interface must be receiving more bytes than it transmits and at
least 1 MiB/s. Two other online CPUs must stay below 60% busy and 25% softirq
in both halves. The candidate mask contains these spare CPUs; one RX queue can
fan flows across multiple CPUs. Every queue mask must be readable and zero
in all three snapshots. Changed interface identity, CPU topology or queue
set, incomplete counters, idle traffic and a nonzero existing mask yield a
`hold` result or an error. There is no automatic apply path.

The CPU, NET_RX and softnet counters are host-wide. Interface byte counters
establish concurrent receive load but do not prove all host packet work came
from that VAP. The candidate is a hypothesis for an opt-in A/B/A trial with
receiver goodput and loaded RTT measured together. The T2 bilateral trial
improved goodput to roughly 2.45 Gbit/s while raising loaded RTT p95 to
22–29 ms; this command does not approve a mask for latency-sensitive traffic.

The testdata files are reduced **exact** before/after snapshots from the
bilateral T2 campaign at commit `6094083` (`bench.tgz`). Those brackets verify
single-interval classifications only; they contain no fabricated midpoint.
An explicitly synthetic three-snapshot unit test checks the sustained-hotspot
decision. The OpenWrt guest test checks that an idle single-queue interface
returns `hold` through the normal CLI.

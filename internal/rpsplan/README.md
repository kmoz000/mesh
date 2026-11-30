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
`hold` result or an error. The planner itself performs no writes.

The CPU, NET_RX and softnet counters are host-wide. Interface byte counters
establish concurrent receive load but do not prove all host packet work came
from that VAP. The candidate is a hypothesis for an opt-in A/B/A trial with
receiver goodput and loaded RTT measured together. The T2 bilateral trial
improved goodput to roughly 2.45 Gbit/s while raising loaded RTT p95 to
22–29 ms; use an explicit application latency budget when exercising a candidate.

The testdata files are reduced **exact** before/after snapshots from the
bilateral T2 campaign at commit `6094083` (`bench.tgz`). Those brackets verify
single-interval classifications only; they contain no fabricated midpoint.
An explicitly synthetic three-snapshot unit test checks the sustained-hotspot
decision. The OpenWrt guest test checks that an idle single-queue interface
returns `hold` through the normal CLI.

## Bounded application on a live wireless interface

Start a normal transfer and run the following on its receiving node. Supply a TCP service that accepts short-lived connections and is reachable across the measured wireless path.

```sh
cameshd radio rps-trial -window 6s -duration 20s -latency-budget 10ms \
  -source 10.98.98.1 -route-dev br-lan -service 10.98.98.2:5206 wmbh0
```

The addresses, VAP and bridge are examples. A hold decision leaves the queues alone. A candidate must pass three baseline TCP handshakes within the supplied budget. The program binds the probe to the source address and route interface. For a bridge, it resolves the next hop to the selected wireless port. Only a live candidate can change initially unconfigured receive queues. An existing RFS allocation, competing trial or changed identity prevents application.

During the temporary change the program checks service roughly five times per second. A failed connection or two over-budget handshakes within a complete five-sample window ends the trial. The latency budget applies to TCP handshake time; an independent probe is required to characterize loaded ICMP p95. The worker always rolls back at its deadline or when the supervising process exits. The supervisor independently checks restoration if the worker exits. Queue file descriptors remain pinned throughout, and restoration leaves externally changed masks untouched. Output includes the measured plan, the applied mask and the restoration outcome. The trial is local to one node and requires explicit invocation on each participating endpoint.

The trial can discover its probe source and local route device from the peer service, on either an AP or a station. For example, run `cameshd radio rps-trial -service "$PEER_SERVICE" -latency-budget 10ms "$WIRELESS_IFACE"` during traffic. A bridged AP must still forward to that peer through the selected wireless port. An unrelated Ethernet or management route cannot authorize steering. Explicit source and route-device options remain available for source-policy routing.

Use `cameshd radio calibrate CAMPAIGN.json` to compare the receiver goodput, probe loss and loaded p95 of independently measured stock and trial windows. Its optional next probe uses the matched directional measurements and caller's budget. [Calibration input and field examples](../calibration/README.md)

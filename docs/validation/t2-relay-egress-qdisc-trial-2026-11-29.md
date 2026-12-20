# T2 relay egress qdisc diagnostic, 2026-11-29 UTC

This was one temporary, router-local data-plane experiment on the installed
`22c49f1` candidate. It did not change the wmeshd binary, radio configuration,
TDMA setting, UCI, or persistent files. The link remained a single 160 MHz
`wmesh-bh` association; this is not a client or MLO throughput result.

The relay `wmbhsta0` and root `wmbh0` both began with the exact
`tc -d qdisc show` text `qdisc noqueue 0: root refcnt 2 ` (plus newline).
The relay had no `tc` filters or classes. The relay radio route to
`10.98.98.1` used `wmbhsta0`; overlay management to `10.255.255.38` used
`wantastic0`, and external default routing used `eth0`. QCA NSS/PPE/SFE
modules were loaded, so we verified actual qdisc counters under traffic.

Fresh 10-second, four-stream, source-bound TCP runs measured separate-direction
receiver goodput of **1,234 Mbit/s relay→root** and **1,459 Mbit/s
root→relay**. The diagnostic cap was derived as
`floor_to_25_Mbit(0.55 × min(1234, 1459)) = 675 Mbit/s`.
The 55% factor reserved airtime for the reverse direction; it is a trial
parameter, not a production setting or a radio capability constant.
These iperf summaries were contemporaneous terminal readings; the original
iperf output was not saved as a raw file.

The staged guard `tools/t2-relay-egress-trial-guard.sh` required the exact
`noqueue` snapshot, no class/filter, expected STA identity, association and
radio route, independent overlay route, and radio/overlay ICMP. A detached
watchdog was armed before applying `tc qdisc replace dev wmbhsta0 root tbf
rate 675mbit burst 512kb latency 20ms`. The guard had a 60-second monotonic
uptime deadline and restored on path/association/qdisc drift. Three mock-router
tests passed for normal timeout, attach rejection, and association drift.
The first live preflight saw one overlay ICMP miss; a direct retry and repeat
preflight succeeded before any qdisc write. The guard retained one-miss abort.

| Case | Relay→root receiver | Root→relay receiver | Aggregate |
| --- | ---: | ---: | ---: |
| 15 s P4 bidirectional with relay egress TBF 675 Mbit/s | 620 Mbit/s | 909 Mbit/s | 1,529 Mbit/s |
| 15 s P4 bidirectional after restoring `noqueue` | 1,349 Mbit/s | 183 Mbit/s | 1,532 Mbit/s |

Both runs used `iperf3 -c 10.98.98.1 -B 10.98.98.2 -p 5201 -P 4 -t 15
--bidir -f m`. The shaped relay sender sum reported zero retransmissions.
At the end of the shaped run, the TBF reported **1,256,936,428 bytes**,
**1,373,066 packets**, **562,562 overlimits**, and **zero drops**. This
demonstrates that the Linux qdisc intercepted this router-to-router egress
traffic despite the available Qualcomm acceleration modules. The `tc -s`
snapshot was a contemporaneous terminal reading and was not saved as a raw
file.

We explicitly restored `noqueue` immediately after the shaped run. The
restored `tc -d qdisc` output byte-matched the pretrial snapshot, and the
relay remained associated to `02:03:7f:12:dd:df` at 6595 MHz. The relay
`/usr/sbin/wmeshd` SHA-256 remained
`921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647`.
The router-local watchdog was also armed to restore by deadline.

Independent host ICMP over the overlay recorded **258/258 replies** from each
router during a 150-second interval. Source-bound 100 ms backhaul ICMP ran
through baseline and the trial: **800/800 replies in each direction**, with
valid timing and zero scheduler misses. Across the whole 80-second probe
window, root-source RTT median/p95/max was **2.216/5.888/12.682 ms**, and
relay-source RTT median/p95/max was **1.757/5.406/11.507 ms**. The probe
files are not phase-labeled, so these latency summaries cover more than the
15-second shaped load and cannot isolate the load's latency effect.

The trial shows a **reproducible way to intercept and shape relay egress** and
a better bidirectional split in this one B/A sequence. It did not increase
aggregate bidirectional goodput or achieve symmetric 800/800 Mbit/s. A single
pair and one order are insufficient to select a deployed policy. The measured
cap was temporary and has been removed.

Raw probe JSON, host overlay monitor JSONL, and a SHA-256 manifest are in
[`raw/qdisc-20261129`](../../raw/qdisc-20261129/).

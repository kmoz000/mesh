# Directional goodput calibration

Run this on Linux or an OpenWrt target with a completed measurement campaign. The command reads one JSON document from a file or standard input. It reports measured operating points and optional next probes. It performs no traffic generation, CPU steering, radio configuration or persistent installation.

```sh
cameshd radio calibrate internal/calibration/testdata/t2-backhaul.json
cameshd radio calibrate - < internal/calibration/testdata/t2-sweep.json
```

Use one `condition` for the same workload, path, endpoints, association, measurement method and duration. Repeat it in each window. Give every distinct window in a direction its own `run_id`. Include every attempted window, including failures. Change `profile` for the treatment being compared (for example stock queues versus an explicitly tested RPS profile). Treat a changed route, traffic direction, station role, channel, stream count or timing method as a separate comparison. Names identify the operator's observed configuration; the command cannot verify physical setup from a JSON file.

Each direction specifies its existing `baseline` profile and offer. Record aggregate sender `offered_bps` for a paced test. For unpaced TCP set `unpaced: true` and `offered_bps: null`. Record actual `receiver_bps` from received payload bytes divided by the full common transfer interval, with loaded `loaded_p95_ms`, `probes_sent` and `probes_received` from the same window. An unavailable p95 is null. The loss budget applies to these probes. To enforce a TCP quality budget, supply `limits.max_tcp_retransmits_per_gib`, each window's actual `sender_tcp_retransmits`, and `receiver_bytes` over the same streams and interval. The command divides the count by receiver payload in GiB (2³⁰ bytes). Missing counters or a zero denominator cannot qualify under this budget. Omitting the budget preserves the latency/receiver/probe-loss policy. UDP application loss requires separate measurement.

Supply the service budgets (`max_p95_ms`, `max_loss_pct`, optional `min_receiver_bps`), a minimum of 20 replies per p95, and at least two independent repeats. `fastest_qualified` ranks each point by the lowest observed receiver goodput across its repeats. Every submitted window at that point must meet the budgets. The baseline stays selected unless the candidate's worst run exceeds the baseline's best by the caller's `min_gain_pct`, or a compliant candidate restores service when every sufficient baseline repeat missed a budget. An absent or undersampled baseline stays selected and may have no measured qualification. The result applies to the observed campaign; the capacity ceiling remains unknown.

An optional `search` object sets the profile, aggregate offer bounds, resolution and total per-direction run budget, including earlier runs in the campaign. A passing single window gets a repeat before promotion. Between a confirmed service-quality pass and a higher observed miss, the next probe bisects the interval. With no upper miss it explores higher within the requested bounds, using measured receiver goodput to size the step. Unpaced receiver goodput can seed the first paced measurement. The search stops at its budget, resolution, bound, or an observed higher offer that delivers no additional payload. `next_probe` describes a proposed measurement. Append its actual result with a new run ID and rerun the command.

## Recorded examples

The backhaul fixture retains stock A1/A2, unpaced bilateral RPS B0, paced B1/B2 and the independent repeat from the same four-process, eight-stream T2 run. At p95 ≤10 ms and zero lost probes, both directions selected the twice-tested 2.040 Gbit/s aggregate offer. Minimum observed goodput was 2.033 Gbit/s up and 2.030 Gbit/s down. The 2.120 Gbit/s offer qualified for an upload repeat and exceeded the download latency limit. The downlink midpoint proposal was 2.080 Gbit/s. Profile names describe this particular temporary field trial. [Normalized input](testdata/t2-backhaul.json)

The two-stream sweep used the first offer as the example baseline for each direction. Download at 1.4992 Gbit/s offered passed twice. Upload at 1.8202 Gbit/s offered produced p95 values of 9.817 and 13.303 ms, leaving upload without a qualified point under 10 ms. All eight recorded windows are present once. [Input](testdata/t2-sweep.json) · [Field method and raw evidence](../../docs/validation/evidence/t2-two-stream-qualification/sweep/README.md)


The 2.040 Gbit/s backhaul offer had zero TCP retransmits in its first pair of windows. The repeat had 288 up over 2,040,392,560 receiver bytes and 284 down over 2,040,120,976 bytes, or 151.558 and 149.473 retransmits/GiB respectively, with all 60 pings answered. For example, adding a 100 retransmits/GiB budget would retain the stock baseline in both directions of this campaign. The 100/GiB limit is an example caller policy. [Field counters](../../docs/validation/evidence/t2-root-parent-handover/queue-pacing/results.json)

```sh
jq '.limits.max_tcp_retransmits_per_gib = 100' internal/calibration/testdata/t2-backhaul.json | cameshd radio calibrate -
```

The separate seven-window directional follow-up recorded **2.08 Gbit/s offered up** and **2.10 Gbit/s offered down** passing twice. Their minimum receiver payload rates were 2.072 and 2.092 Gbit/s respectively. The upload repetitions recorded zero and one sender retransmit. Both download repetitions recorded zero. With a zero-retransmit budget the downlink still qualifies and no uplink qualifies. This campaign contains no fresh stock control, so it reports the fastest qualified offers and retains its declared baseline. [Normalized follow-up](testdata/t2-directional.json) · [Field counters](../../docs/validation/evidence/t2-root-parent-handover/directional-pacing/results.json)

For unpaced forwarded traffic, `queue_search` explores the router's gross egress ceiling independently of sender pacing. Its bounds are `min_qdisc_bps`, `max_qdisc_bps` and `resolution_bps`. Identify the queue type, burst and child parameters in the profile. Supply `qdisc_bps`, the measured `qdisc_sent_bytes` delta on that egress queue, and the same window's `receiver_bytes`. The queue must account for at least the received payload. Upward exploration stops when a higher ceiling’s best delivered goodput is at or below a lower ceiling’s worst, with the required number of independent repeats and acceptable latency, loss and any configured retransmission budget at both ceilings. This bounds the search for the measured workload. The next probe is a measurement proposal. The command never installs queues.

In the [forwarded T2 campaign](testdata/t2-forwarded.json), `down` sends from the relay namespace to the root and `up` sends from the root to that namespace. The 2.30 Gbit/s gross ceiling qualified twice toward the root. In reverse it met the latency budget and missed the payload floor. The [subsequent 2.37 Gbit/s reverse trial](../../docs/validation/evidence/t2-root-parent-handover/private-vlan-fq-codel-2370-root/README.md) also missed the floor. A larger gross ceiling can deliver less payload.

## Simultaneous two-way traffic

Use a single direction named `balanced` when both ends are sending during each measurement. Set `offered_bps` to the equal offer **per direction** or use an unpaced point. For each run record the forward receiver and sender counters as usual and put the reverse leg's `receiver_bps`, `receiver_bytes` and `sender_tcp_retransmits` in `counterflow`. Both legs must cover the same transfer interval and the loaded RTT probes must fall inside their overlap. A pair of sequential tests cannot supply this observation.

The calibrator ranks each run by its slower receiver, checks the TCP retransmission budget separately for each sender, and searches one common offer per direction. The minimum and maximum receiver results summarize this slower-leg metric over repeats. Each candidate must meet the service budgets on every repeat. Include a stock control to compare the joint operating point against the current configuration.

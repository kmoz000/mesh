# Matched A/B/C ICMP RTT logger — source-only checkpoint

Status: **NO-GO for device staging or live use.** The C source has not been
built or exercised in the disposable OpenWrt VM. The external exact-PID
supervisor, root/relay route and bridge admission, and result collection still
need review.

## CLI and schedule

\`t2-matched-service-icmp-rtt clock\` prints root CLOCK_MONOTONIC nanoseconds.
\`t2-matched-service-icmp-rtt probe A|B|C NONCE32 ROOT_BR_IFINDEX UDP_LOAD_START_MONO_NS\`
requires a load target 10.25–15 seconds in the future. It opens raw ICMP
sockets bound to root br-lan and each exact root source address, then flushes
a \`# ready=1\` receipt before the first scheduled echo at load start minus
10 seconds. The host must confirm this receipt before admitting the trial.
UDP TX may start later when its target is within its own admission window.

There are exactly 600 scheduled 50 ms epochs: indices 0–199 idle, 200–399
load, 400–599 post. Arms A/B use the 6/5 GHz peer respectively. Arm C
alternates by index, giving 100 attempts per band in each phase. Each ICMP
request has 64 data bytes plus the 8-byte ICMP header. The nonce, arm, band,
index, IP source, reply ingress ifindex, and checksum are checked before a
reply counts. A missed send epoch or echo has a CSV row and counts as loss;
RTT percentiles use only matched replies. Eligibility requires at least 199
of 200 replies in each phase.

Output begins with a ready line and then CSV header/600 rows:
\`index,phase,path,planned_mono_ns,sent_mono_ns,reply_mono_ns,rtt_ns,status\`.
The source-only Python reader requires the captured process exit code, strictly
validates schedule/identity, and computes phase p50/p95/p99 and loss. Any
nonzero exit, interrupted row, or missed send epoch makes every phase
ineligible even if it has 199 replies. The C logger caps all received packets
at 2,400 and invalid packets at 600; exceeding either cap terminates
inconclusively. It enforces at least 47.5 ms between actual sends; a late
target that cannot fit this gap within the 25 ms lateness budget becomes a
missed epoch. The C loop has a 40-second monotonic hard bound;
an independent device-local exact-PID watchdog is still needed because a
blocked output write can prevent the process from reaching that bound.

## Remaining gates

1. Build only in the hosted disposable ARM/OpenWrt VM; verify raw-socket ABI,
   root br-lan ingress/source matching, packet format, and clean 600-row
   termination. Inject >2,400 irrelevant packets and >600 invalid packets;
   assert nonzero terminal result, bounded CPU/elapsed time, and no eligible
   phase. Force a 20 ms scheduling slip then verify adjacent sent timestamps
   remain at least 47.5 ms apart or one epoch is marked missed. Test loss,
   signal, and blocked-output faults.
2. Review and pin a device-local watchdog and host cleanup transaction. Keep
   root WAN, both radio paths, relay management, and bridge state under
   independent monitors. No firewall, route, bridge, or radio changes by this
   logger.
3. Verify live read-only source/interface routes and peer reply admission
   before any one-shot trial. A bound br-lan socket and source IP alone do not
   prove which radio carried each echo; collect per-band interface/FDB or
   packet evidence before making path-specific claims.

Pure checks: \`PYTHONDONTWRITEBYTECODE=1 python3 tools/test_t2_matched_service_icmp_analysis.py -q\`.
Call \`summarize(receipt_text, process_exit=actual_exit_code)\`; never infer a
successful run from the CSV alone.

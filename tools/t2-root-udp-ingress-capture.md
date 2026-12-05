# Bounded root ingress capture for the T2 route observer

`t2-root-udp-ingress-capture.c` is a read-only Linux packet capture for the
four root interfaces `wmbh0`, `wmbh1`, `br-lan`, and `eth0`. It opens one `AF_PACKET`
`SOCK_DGRAM` socket per interface with `ETH_P_IP`; it does not use promiscuous
mode or create children, routes, addresses, firewall rules, or radio settings.
It accepts only IPv4, unfragmented UDP to `198.18.0.1:52151` with an exact
1200-byte `WMR1` payload. On the two radio interfaces and `br-lan` it logs
ingress packets separately; on `eth0` it logs outgoing packets as a potential
WAN leak. A bridge row indicates visibility at the bridge, not proof of
which physical radio carried the frame. The same nonce and sequence can
appear on a radio and `br-lan`; do not count those rows as separate delivered
datagrams. Each CSV row has
the actual interface index and packet type, receive clocks, source address,
TTL, run nonce, sequence, and sender clocks.

The destination **must remain unassigned on the root**. The relay observer's
TTL 1 packets can arrive on a root radio and expire when the root attempts
to forward them. No root application receiver or return route is required.
Root radio ingress is the evidence; missing packets can be caused by QSDK
offload and do not prove a path was unused. `eth0` output with the same nonce
is a concerning leak and the tool exits 4 after the capture window.

## Invocation and limits

Build for the target Linux architecture in a disposable hosted build. Pass
the root's independently read boot ID and interface indices as arguments:

```text
t2-root-udp-ingress-capture 3 BOOT_ID WMBH0_INDEX WMBH1_INDEX BR_LAN_INDEX ETH0_INDEX
```

Duration is required and limited to 1–60 seconds. The tool writes a `ready=1`
line **only after** all four sockets bind and the boot/indices match. Start
the relay observer only after that line. It checks a `CLOCK_MONOTONIC`
absolute deadline around `poll`, including idle periods and interrupted
polls. It stops with exit 3 if it scans 200,000 IP frames, logs 1,200 matches,
or sees a truncated frame; those runs are incomplete evidence. Output is at
most 1,200 CSV data rows. A failed CSV write or flush also fails the run.
SIGINT/SIGTERM closes all sockets and records the signal in the summary. The
program creates no device files; a caller that redirects output owns that
file and its cleanup.

## Qualification before a loaded run

1. Compile and run parser/argument checks in the hosted ARM environment.
   Verify bad duration, boot ID, and interface indices return before `ready`.
2. On the root, read boot ID and the four indices without changing network
   state. First run a 2–3 second **no-sender** capture in the foreground.
   Confirm it prints `ready`, exits itself on an empty socket near the
   monotonic deadline, and leaves no process. This is the critical regression
   check: root `tcpdump -G/-W` did not self-exit when idle.
3. Only then run a short five-packet relay trial at 5 packets/s. Match each
   root row's nonce and sequence to the relay sender CSV. Check the root
   `wmbh0`/`wmbh1`, `br-lan`, and `eth0` rows separately. Pin the root boot ID
   and indices again immediately before the trial. Preserve both complete
   CSVs, summaries, executable hash, boot ID and interface indices.

The earlier three-socket baseline saw zero matches when the relay reported
five sends; a later one-hop traceroute reached the root. This four-socket
revision has **not** yet been built or qualified on the root. If it fails its
idle self-exit test, stop; do not fall back to the unexecuted `root-start.sh`
or `root-watch.sh` drafts. A host-controlled emergency cleanup should target
the exact process PID and `/proc/PID/stat` start time and verify it exited;
it must not remove any address or firewall state because this tool adds none.

# T2 backhaul ICMP probe

Build a static ARM64 binary from the repository root:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags='-s -w' -o build/t2-probe-arm64 ./tools/t2-probe
```

Stage the binary in T2 tmpfs to avoid consuming limited router overlay space.
While inducing an AP-side fault, run:

```sh
/tmp/t2-probe -source 10.98.98.1 -target 10.98.98.2 -interval 100ms -duration 60s -wait 1s -output /tmp/t2-radio-probe.json
```

For **shadow adaptation evidence only**, add `-adaptation-evidence` and an
explicit `-interface`. This mode requires an exact 100 ms interval, a 15–60 s
window, an absolute new output path under `/tmp`, and at most 1 s reply wait.
It verifies that the source address belongs to the interface and that the
kernel route to the target retains both source and interface before and after
the run. It records the kernel boot ID again at the end and a monotonic
uptime-derived `run_sequence`. It writes a private 0600 JSON file through an
atomic no-overwrite publish. `evidence_complete` is false if the route, boot,
timing or local transmissions fail. This profile still cannot prove an
action-free interval or attack attribution; the online adapter requires a
separate trusted journal and never trains from a probe alone. Keep evidence
under the router's `/tmp` tmpfs and remove consumed runs so it cannot fill RAM.

Start it detached **before** a disruptive trial so loss of SSH does not stop
the measurement. The current T2 firmware has `/usr/bin/nohup` and no
`setsid`; verify the PID and output from a second SSH session before fault
injection. This protects against SSH hangup, not reboot or a broken network
path. A reboot trial still needs an independent external capture and a
router-local boot rollback guard:

```sh
nohup /tmp/t2-probe -source 10.98.98.1 -target 10.98.98.2 \
  -interval 100ms -duration 180s -wait 1s \
  -output /tmp/t2-radio-probe.json \
  >/tmp/t2-radio-probe.stderr 2>&1 </dev/null &
probe_pid=$!
echo "$probe_pid" >/tmp/t2-radio-probe.pid
```

The probe binds the source IPv4 address and uses one raw ICMP socket. For
client qualification, pass `-interface wlan0` to bind that socket to
the observed Wi-Fi device; the JSON records the device. This fails closed if
the interface cannot be bound and prevents a client probe from silently using
an overlay route. Router backhaul probes can use the same option when the
associated interface is known. Each run has a random ICMP ID and nonce; replies with a different source, ID,
nonce, or sequence are ignored. A single reader runs alongside the paced
sender, with memory bounded by the configured probe count. `-wait` is both
the maximum accepted reply age and the final drain time. A delayed reply is
counted as lost; its occurrence is reported in `late_replies`.

Run as root or with `CAP_NET_RAW`. The JSON contains one `samples` entry for each request, with RFC3339 send and reply timestamps carrying their timezone offset, RTT in milliseconds when answered, and any send error. The summary reports loss and the longest run of unanswered requests. `longest_no_reply_ms` is the number of unanswered requests multiplied by the configured interval; it is a sampling estimate, not an exact outage duration. Replies arriving after `-wait` are counted as unanswered.

`sent` counts scheduled probe slots, while `transmitted` counts successful
socket writes. If the process misses an entire 100 ms send deadline, it
records `scheduler_missed_deadline`, skips that slot instead of bursting
packets, sets `timing_valid=false`, and reports `scheduler_misses` and
`max_send_lateness_ms`. The analyzer rejects that trace for a release timing
gate. A reboot can remove `/tmp` evidence, so pair the router probe with an
independent external traffic capture during reboot trials.

The current probe also records the router boot ID, an uptime anchor, and
`sent_uptime_ms`/`reply_uptime_ms` for every sample. Its uptime anchor has an
explicit error bound because `/proc/uptime` is centisecond-rounded. To align
same-router daemon restart markers from the persistent restart scripts, run:

```sh
python3 tools/t2-probe/analyze.py trace.json --restart-log restart-log.txt
```

The analyzer requires the same boot ID, ten complete numbered trials for a
ten-trial log, and traffic samples before and after each restart. It rejects
an uncovered interval or a marker from another boot. Keep the probe and
restart script on the same router; separate routers have independent uptime
clocks. UTC timestamps remain useful for reading logs but are not used for
this alignment.

`-output` defaults to stdout. Keep the probe duration below 65,535 requests (about 109 minutes at 100 ms), since ICMP sequence numbers are 16 bits.

Analyze a trace with `python3 tools/t2-probe/analyze.py trace.json`. To measure recovery from a fault, record synchronized UTC markers in a separate JSON file and pass `--events markers.json`:

```json
{
  "fault_start_at": "2026-11-26T05:27:10.000Z",
  "fault_end_at": "2026-11-26T05:27:18.000Z",
  "baseline_associated_links": 2
}
```

`baseline_associated_links` must be measured from association or MLO state before the fault. AP `ENABLED` and interface `UP` alone do not prove two active links. The analyzer also accepts older one-second fault `.txt` logs, but their uptime fault markers cannot be aligned exactly with ping sequences, so fault-to-recovery time remains unknown.

Even without event markers, `recovery_from_first_missing_ms` measures the interval from the first unanswered send in the longest loss run to the first subsequent reply. This is a traffic recovery measurement, not fault-onset-to-recovery time.

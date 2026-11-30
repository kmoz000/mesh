# Real client roaming measurement

Run on a Linux Wi-Fi client while a separate wired server answers ICMP and
serves throughput traffic. The client must have an independent management path
if the test intentionally disrupts its Wi-Fi. The tools only observe; they do
not trigger a roam or scan. Use a qualified Wi-Fi 6 or Wi-Fi 7 client and
record its chipset, driver, band, channel width, security, AP BSSIDs, topology
and firmware alongside the files.

Build the source-bound probe for the client architecture, then on the **same
client boot** start both captures before inducing a roam:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o t2-probe ./tools/t2-probe
sudo ./t2-probe -source CLIENT_IP -target WIRED_SERVER_IP \
  -interface wlan0 -interval 100ms -duration 180s -wait 1s \
  -output client-probe.json &
python3 tools/client-roam/watch.py --interface wlan0 \
  --interval-ms 100 --duration-s 180 --output client-association.jsonl &
wait
python3 tools/client-roam/analyze.py client-probe.json client-association.jsonl \
  > client-roaming-result.json
```

Run a concurrent source-bound TCP test to the wired server and retain its
receiver goodput, retransmissions and exact timestamps. Repeat at least ten
roams per client/security/path condition. Do not mix direct client→root and
client→relay→root results. The analyzer reports each confirmed BSSID change,
sampled traffic loss, recovery from the first missed probe, and RTT tails. It
rejects timing-invalid traces, missing polls, mismatched kernel boots,
uncovered transitions and overlapping trials. A return to the same BSSID is a
reconnection, not a roam.

The probe binds its raw socket to the observed Wi-Fi device, and the analyzer
rejects a missing or different device. `iw dev IFACE link` is polled without
`SCAN`; a transition occurred somewhere
between observations. The reported event uncertainty includes the poll gap and
command duration. A 100 ms ICMP cadence can miss a shorter outage, so zero
missed probes means **no sampled loss**, not zero interruption. The analyzer
cannot prove that Wi-Fi caused a loss or that throughput improved; keep AP and
server traces and the actual RF state with the result.

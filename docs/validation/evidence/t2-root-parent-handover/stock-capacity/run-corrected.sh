set -eu
export LC_ALL=C
mode=$1
case "$mode" in forward) set -- ;;reverse) set -- -R ;;*) exit 2;;esac
d=$(mktemp -d /tmp/camesh-published-goodput.XXXXXX)
trap 'rm -rf "$d"' EXIT
umask 077
test "$(pidof cameshd)" = 19472
test "$(cat /etc/wmeshd/parent-controller-transition/committed)" = 19472/37336094
test "$(awk '{print $22}' /proc/19472/stat)" = 37336094
test "$(cat /sys/class/net/wmbh0/ifindex)" = 61
ip -4 route get 10.98.98.2 from 10.98.98.1 |grep -q 'dev br-lan'
bridge fdb show |grep -q '00:03:7f:12:1b:1b dev wmbh0 master br-lan'
for q in /sys/class/net/wmbh0/queues/rx-*/rps_cpus; do test "$(cat "$q")" = 0;done
peer() {
  iw dev wmbh0 station get 00:03:7f:12:1b:1b | awk '/rx bytes:/ {print "rx_bytes=" $3} /tx bytes:/ {print "tx_bytes=" $3} /tx retries:/ {print "retries="$3} /tx failed:/ {print "failed="$3} /signal:/ {print "signal_dbm="$2} /tx bitrate:/ {print "tx_phy_mbps="$3} /rx bitrate:/ {print "rx_phy_mbps="$3}'
}
echo BEFORE_PEER; peer
printf 'before_uptime='; cut -d' ' -f1 /proc/uptime
iperf3 -c 10.98.98.2 -B 10.98.98.1 -p 5201 --connect-timeout 2000 -P 8 -t 8 -J "$@" >"$d/test.json" 2>"$d/errors" & job=$!
usleep 500000
printf 'probe_begin_uptime='; cut -d' ' -f1 /proc/uptime
echo PROBE
(
    i=0
    while [ "$i" -lt 60 ]; do
        ( ping -I 10.98.98.1 -c 1 -W 1 10.98.98.2 > "$d/ping.$i" || : ) &
        usleep 100000
        i=$((i + 1))
    done
    wait
)
i=0
while [ "$i" -lt 60 ]; do
    ms=$(sed -n 's/.*time[=<]\([0-9.]*\) ms.*/\1/p' "$d/ping.$i")
    printf 'probe_seq=%d rtt_ms=%s\n' "$i" "${ms:-timeout}"
    i=$((i + 1))
done
printf 'probe_end_uptime='; cut -d' ' -f1 /proc/uptime
if ! kill -0 "$job" 2>/dev/null; then echo transfer_ended_before_probe=true;fi
rc=0; wait "$job" || rc=$?
printf 'end_uptime=';cut -d' ' -f1 /proc/uptime
echo "iperf_rc=$rc"; echo AFTER_PEER; peer
echo IPERF
cat "$d/test.json"; exit "$rc"

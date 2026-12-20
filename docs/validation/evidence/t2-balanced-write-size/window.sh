set -eu
case "$1" in a1|a2) block=131072;; b1|b2) block=32768;; *) exit 2;; esac
label=$1; bps=$2; mask=$3
test "$(pidof cameshd)" = 19472
iw dev wmbh0 info | grep -q '6595 MHz), width: 160 MHz'
iw dev wmbh0 station get 00:03:7f:12:1b:1b > "$label.before"
ip route get 10.98.98.2 from 10.98.98.1 | grep -q ' dev br-lan '
check_masks(){ for q in /sys/class/net/wmbh0/queues/rx-*/rps_cpus; do test "$(cat "$q")" = "$mask"; done; }
check_masks
cut -d' ' -f1 /proc/uptime > "$label.window"
pids=''
for port in 5202 5203 5204 5205; do
 set --
 if [ "$port" -ge 5204 ]; then set -- -R; fi
 if [ "$bps" -gt 0 ]; then set -- "$@" -b "$((bps / 4))"; fi
 iperf3 -c 10.98.98.2 -B 10.98.98.1 -p "$port" -l "$block" -t 18 -P 2 --connect-timeout 1500 -J "$@" > "$label.$port.json" & pids="$pids $!"
done
( sleep 1; ./probe -source 10.98.98.1 -target 10.98.98.2 -interface br-lan -interval 100ms -duration 16s -wait 300ms -output "$label.probe.json" ) & probe=$!
rc=0
for pid in $pids; do wait "$pid" || rc=1; done
cut -d' ' -f1 /proc/uptime >> "$label.window"
wait "$probe"
check_masks
iw dev wmbh0 station get 00:03:7f:12:1b:1b > "$label.after"
exit "$rc"

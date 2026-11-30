set -eu
slot=$1; mask=$2
test "$(pidof cameshd)" = 19472
case "$slot" in s[0-6]) ;; *) exit 2;; esac
case "$3" in 210000000|168000000|134400000|107520000|86016000) set -- -b "$3" ;; *) exit 2;; esac
iw dev wmbh0 station get 00:03:7f:12:1b:1b > "$slot.before"
check(){ for q in /sys/class/net/wmbh0/queues/rx-*/rps_cpus; do test "$(cat "$q")" = "$mask"; done; }
check
cut -d' ' -f1 /proc/uptime > "$slot.window"
pids=''
for port in 5202 5203 5204 5205; do
 iperf3 -c 10.98.98.2 -B 10.98.98.1 -p "$port" -R -t 18 -P 2 -l 131072 --connect-timeout 1500 -J "$@" > "$slot.$port.json" & pids="$pids $!"
done
( sleep 1; ./probe client 160 > "$slot.service.jsonl" ) & probe=$!
rc=0; for pid in $pids; do wait "$pid" || rc=1; done
cut -d' ' -f1 /proc/uptime >> "$slot.window"
wait "$probe"
check
iw dev wmbh0 station get 00:03:7f:12:1b:1b > "$slot.after"
exit "$rc"

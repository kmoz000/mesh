set -eu
slot=$1; mask=$2
test "$(pidof cameshd)" = 19472
case "$slot" in a1|a2) tos=0;; b1|b2) tos=32;; *) exit 2;; esac
set -- -b 262500000 --tos "$tos"
iw dev wmbh0 station get 00:03:7f:12:1b:1b > "$slot.before"
check(){ for q in /sys/class/net/wmbh0/queues/rx-*/rps_cpus; do test "$(cat "$q")" = "$mask"; done; }
check
cap_exe=$(readlink -f "$(command -v tcpdump)")
tcpdump -p -U -s 64 -i wmbh0 -w "$slot.bulk.pcap" -c 4 'src host 10.98.98.2 and dst host 10.98.98.1 and tcp src portrange 5202-5205 and ip[2:2] > 500' 2>"$slot.bulk.log" & bulk_cap=$!
tcpdump -p -U -s 64 -i wmbh0 -w "$slot.echo.pcap" -c 4 'src host 10.98.98.2 and dst host 10.98.98.1 and tcp src port 5206 and ip[2:2] > 500' 2>"$slot.echo.log" & echo_cap=$!
cleanup_cap(){ for pid in "$bulk_cap" "$echo_cap"; do [ "$(readlink /proc/$pid/exe 2>/dev/null || :)" = "$cap_exe" ] && tr '\000' ' ' < /proc/$pid/cmdline | grep -Fq "$slot." && kill "$pid" 2>/dev/null || :; done; }
trap cleanup_cap EXIT
sleep 1
kill -0 "$bulk_cap" && kill -0 "$echo_cap"
cut -d' ' -f1 /proc/uptime > "$slot.window"
pids=''
for port in 5202 5203 5204 5205; do
 iperf3 -c 10.98.98.2 -B 10.98.98.1 -p "$port" -R -t 18 -P 2 -l 131072 --connect-timeout 1500 -J "$@" > "$slot.$port.json" & pids="$pids $!"
done
( sleep 1; ./probe client 160 > "$slot.service.jsonl" ) & probe=$!
rc=0; for pid in $pids; do wait "$pid" || rc=1; done
cut -d' ' -f1 /proc/uptime >> "$slot.window"
wait "$probe"
cleanup_cap
wait "$bulk_cap" || :
wait "$echo_cap" || :
trap - EXIT
check
iw dev wmbh0 station get 00:03:7f:12:1b:1b > "$slot.after"
exit "$rc"

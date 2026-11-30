set -eu
umask 077
d=$(pwd -P)
case "$d" in /tmp/camesh-bh6-rps.??????) ;; *) exit 2;; esac
mode=$1; dir=$2; rate=$3; mask=$4
case "$mode" in F265|F272a|F272b|F260a|F260b|R260a|R260b|R262a|R262b) ;; *) exit 2;; esac
case "$dir" in up) set -- ;;down) set -- -R ;;*) exit 2;; esac
case "$rate" in 0) ;; 260|262.5|265|272) set -- "$@" -b "${rate}M";;*) exit 2;;esac
key=$mode-$dir
test "$(pidof cameshd)" = 19472; test ! -e "$key.started"; touch "$key.started"
snapshot(){
 for q in /sys/class/net/wmbh0/queues/rx-*/rps_cpus; do test "$(cat "$q")" = "$mask"; done
 test "$(cat /sys/devices/system/cpu/online)" = 0-3
 echo mask="$mask" 
 echo time=$(cut -d' ' -f1 /proc/uptime)
 iw dev wmbh0 station get 00:03:7f:12:1b:1b | awk '/rx bytes:/ {print "rx_bytes=" $3} /tx bytes:/ {print "tx_bytes="$3} /signal:/ {print "rssi="$2} /tx bitrate:/ {print "tx_mbps="$3} /rx bitrate:/ {print "rx_mbps="$3}'
 awk '/^cpu[0-3] /{print}' /proc/stat
}
snapshot > "$key.before"; cut -d' ' -f1 /proc/uptime > "$key.window"
pids=
for p in 5202 5203 5204 5205;do iperf3 -c 10.98.98.2 -B 10.98.98.1 -p "$p" -t 8 -P 2 --connect-timeout 1500 -J "$@" > "$key.$p.json" & pids="$pids $!"; done
(
 usleep 500000
 i=0
 while [ "$i" -lt 60 ]; do
  ( cut -d' ' -f1 /proc/uptime > "$key.$i.probestart"; ping -I 10.98.98.1 -c1 -W1 10.98.98.2 > "$key.$i.ping" || :; cut -d' ' -f1 /proc/uptime > "$key.$i.probeend" ) &
  usleep 100000; i=$((i+1))
 done
 wait
)> "$key.probelog" 2>&1 & probe=$!
rc=0; for pid in $pids; do wait "$pid" || rc=1; done; cut -d' ' -f1 /proc/uptime >> "$key.window"; wait "$probe"
i=0; while [ "$i" -lt 60 ]; do
 ms=$(sed -n 's/.*time[=<]\([0-9.]*\) ms.*/\1/p' "$key.$i.ping")
 echo "$i $(cat "$key.$i.probestart") $(cat "$key.$i.probeend") ${ms:-timeout}"
 i=$((i+1))
done > "$key.latency"
snapshot > "$key.after"; echo "run=$key rc=$rc"; [ "$rc" = 0 ]

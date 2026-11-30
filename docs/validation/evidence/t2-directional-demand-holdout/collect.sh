set -eu
umask 077
s=$(pwd -P)
case "$s" in /tmp/ca-congestion.??????) ;; *) exit 2;; esac
[ "$(stat -c '%u:%a' "$s")" = 0:700 ]
src=10.98.98.1; dst=10.98.98.2; sta=00:03:7f:12:1b:1b; n=wmbh0
mkdir -m700 raw
stamp(){ printf '%s utc=%s uptime=%s\n' "$1" "$(date +%s)" "$(cut -d' ' -f1 /proc/uptime)" >> raw/markers; }
identity(){
 cat /proc/sys/kernel/random/boot_id; cat /proc/uptime; sha256sum cameshd probe plan /etc/config/wireless
 ip route get "$dst" from "$src"; ip neigh show "$dst"; bridge fdb show br br-lan | grep -F "$sta dev $n"; iw dev "$n" info; cat /sys/class/net/$n/ifindex
 iw dev "$n" station get "$sta"; wlanconfig "$n" list sta | grep -i "^$sta"
 for f in /sys/class/net/$n/queues/rx-*/rps_cpus; do echo "$f=$(cat "$f")"; done
 cat /sys/kernel/debug/tdma_radio/wifi2/cfg; cat /sys/class/net/eth0/carrier
}
identity >raw/before
# One process for each capture enforces continuous history for both streams.
stamp start
./probe client 2950 >raw/service.jsonl 2>raw/service.stderr & service=$!
mkfifo rf.pipe rf.input
./challenger < rf.pipe > raw/challenger.jsonl 2>raw/challenger.stderr & challenger=$!
./cameshd predict-sample -continue-on-missing -interface "$n" -peer "$sta" -service-demand -native-service-demand -samples 148 > rf.input 2>raw/rf.stderr & rf=$!
tee raw/rf.jsonl < rf.input > rf.pipe & copier=$!
orig_ifindex=$(cat /sys/class/net/$n/ifindex)
stop=$(($(cut -d. -f1 /proc/uptime)+310))
(
 while [ "$(cut -d. -f1 /proc/uptime)" -lt "$stop" ] && [ ! -e raw/finished ]; do sleep 1; done
 if [ ! -e raw/finished ]; then
  for p in "$rf" "$service"; do [ "$(readlink /proc/$p/cwd || :)" = "$s" ] && kill "$p" || :; done
 fi
) & watchdog=$!
sleep 24
i=0
for kind in ramp decoy abrupt decoy abrupt ramp; do
 i=$((i+1)); stamp "$i-$kind.block-start"
 for phase in moderate heavy; do
  if [ "$kind-$phase" = abrupt-moderate ]; then sleep 10; continue; fi
  if [ "$kind-$phase" = decoy-heavy ]; then sleep 14; continue; fi
  kill -0 "$rf" "$service"
  test "$(cat /sys/class/net/$n/ifindex)" = "$orig_ifindex"
  case "$i" in 1|4|5) direction=-R;; *) direction=;; esac
  k=$i-$phase; ports=5202; streams=4; dur=10; pace='-b 150000000'
  if [ "$phase" = heavy ]; then ports='5202 5203 5204 5205'; streams=2; dur=14; pace=; fi
  stamp "$k.start"; procs=''
  for port in $ports; do
   iperf3 -c "$dst" -B "$src" -p "$port" -P "$streams" -t "$dur" $pace $direction -J > "raw/$k-$port.json" 2>"raw/$k-$port.stderr" &
   procs="$procs $!"
  done
  ( sleep "$((dur+8))"; for p in $procs; do [ "$(readlink /proc/$p/cwd || :)" = "$s" ] && [ "$(readlink /proc/$p/exe || :)" = /usr/bin/iperf3 ] && kill "$p" || :; done ) & guard=$!
  rc=0; for p in $procs; do wait "$p" || rc=1; done
  kill "$guard" 2>/dev/null || :; wait "$guard" 2>/dev/null || :
  stamp "$k.end.rc=$rc"
 done
 stamp "$i-$kind.block-end"; stamp "$i.recovery.start"; sleep 17; stamp "$i.recovery.end"
done
r=0; wait "$rf" || r=1; wait "$service" || r=1; wait "$copier" || r=1; wait "$challenger" || r=1
stamp "capture.end.rc=$r"; identity >raw/after
: >raw/finished
wait "$watchdog" || :
exit "$r"

#!/bin/sh
set -eu
umask 077
s=$(pwd -P)
case "$s" in /tmp/ca-5d.??????) ;; *) exit 2;; esac
[ "$(stat -c '%u:%a' "$s")" = 0:700 ]
src=198.18.88.1; dst=198.18.88.2; sta=06:03:7f:12:46:46
n=$(sed -n 's/^ENDPOINT iface=\([^ ]*\) .*/\1/p' ap.log)
case "$n" in cap????????1) ;; *) exit 2;; esac
TRIAL_AP=$n; export TRIAL_AP
identity(){
 cat /proc/sys/kernel/random/boot_id; cat /proc/uptime; sha256sum cameshd probe plan /etc/config/wireless
 ip route get "$dst" from "$src" | grep -F "dev $n "; ip neigh show "$dst"
 iw dev "$n" info; cat "/sys/class/net/$n/ifindex"
 iw dev "$n" station get "$sta"; wlanconfig "$n" list sta | grep -i "^$sta"
 cat /sys/kernel/debug/tdma_radio/wifi1/cfg; cat /sys/kernel/debug/tdma_radio/wifi1/stats; cat /sys/class/net/eth0/carrier
}
stamp(){ printf '%s utc=%s uptime=%s\n' "$1" "$(date +%s)" "$(cut -d' ' -f1 /proc/uptime)" >> raw/markers; }
if [ "${1:-}" = smoke ]; then identity; ./probe client 10 >smoke.jsonl; [ "$(grep -c '"echo_ok":true' smoke.jsonl)" -ge 3 ]; iperf3 -c "$dst" -B "$src" -p 5202 -t 1 -P 1 -b 1M -J >smoke-iperf.json; grep -q '"sum_received"' smoke-iperf.json; exit 0; fi
mkdir -m700 raw
identity >raw/before
orig=$(cat "/sys/class/net/$n/ifindex")
stamp start
./probe client 1500 >raw/service.jsonl 2>raw/service.stderr & service=$!
./cameshd predict-sample -continue-on-missing -service-demand -native-service-demand -interface "$n" -peer "$sta" -samples 76 >raw/rf.jsonl 2>raw/rf.stderr & rf=$!
(
 sleep 168
 for p in "$service" "$rf"; do [ "$(readlink /proc/$p/cwd || :)" = "$s" ] && kill "$p" || :; done
) & guard=$!
step(){
  k=$1; t=$2; streams=$3; pace=$4; reverse=$5
  kill -0 "$rf" "$service"; [ "$(cat "/sys/class/net/$n/ifindex")" = "$orig" ]
  stamp "$k.start"
  iperf3 -c "$dst" -B "$src" -p 5202 -P "$streams" -t "$t" $pace $reverse -J >"raw/$k.json" 2>"raw/$k.stderr" & p=$!
  (sleep "$((t+6))"; [ "$(readlink /proc/$p/cwd || :)" = "$s" ] && [ "$(readlink /proc/$p/exe || :)" = /usr/bin/iperf3 ] && kill "$p" || :) & limit=$!
  rc=0; wait "$p" || rc=$?; kill "$limit" 2>/dev/null || :; wait "$limit" 2>/dev/null || :; stamp "$k.end.rc=$rc"
}
# Step lengths are measured from the preceding operation's completion.
sleep 20
step control-reverse 6 1 '-b 4M' '-R'; sleep 10
step up-ramp 7 1 '-b 20M' ''; step up-42m 10 2 '-b 21M' ''; sleep 15
step down-46m 10 2 '-b 23M' '-R'; sleep 17
step down-ramp 5 1 '-b 9M' '-R'; step up-unpaced 11 3 '' ''; sleep 15
step control-forward 7 1 '-b 5M' ''
rc=0; wait "$rf" || rc=1; wait "$service" || rc=1
stamp "end.rc=$rc"; identity >raw/after
kill "$guard" 2>/dev/null || :; wait "$guard" 2>/dev/null || :
exit "$rc"

#!/bin/sh
set -eu
p=$(pwd -P); case "$p" in /tmp/ca-native-procd.??????) ;; *) exit 2;; esac
umask 077
for f in /etc/config/wmesh /etc/init.d/wmeshd /usr/sbin/cameshd /etc/wmeshd /tmp/wmesh-state.txt /tmp/wmesh-status.json /var/run/cameshd-native-demand.json /var/run/cameshd-native-demand.json.lock; do
 [ ! -e "$f" ] && [ ! -L "$f" ] || exit 3
done
cleanup(){
 /etc/init.d/wmeshd stop 2>/dev/null || :
 uci -q revert wmesh || :
 rm -f /usr/sbin/cameshd /etc/init.d/wmeshd /etc/config/wmesh /etc/wmeshd/agents.txt /tmp/wmesh-state.txt /tmp/wmesh-status.json /var/run/cameshd-native-demand.json /var/run/cameshd-native-demand.json.lock
 rmdir /etc/wmeshd 2>/dev/null || :
 [ -z "${traffic_pid:-}" ] || kill "$traffic_pid" 2>/dev/null || :
}
trap cleanup EXIT
chmod 700 cameshd
ln -s "$p/cameshd" /usr/sbin/cameshd
cp init /etc/init.d/wmeshd; chmod 755 /etc/init.d/wmeshd
cp config /etc/config/wmesh; mkdir -m700 /etc/wmeshd
printf 'b0000000000000000000000000000003 1 %s\n' "$(head -c32 /dev/urandom | hexdump -ve '1/1 "%02x"')" >/etc/wmeshd/agents.txt
peer=$(cat peer)
uci set wmesh.global.enabled=1; uci set wmesh.global.role=root
uci set wmesh.global.net=574d534801020304; uci set wmesh.global.id=c0000000000000000000000000000001
uci set wmesh.global.native_demand_enabled=1; uci set wmesh.global.native_demand_interface=ap0; uci set wmesh.global.native_demand_peer="$peer"
ping -q -I 198.19.88.1 -i .1 198.19.88.2 > /dev/null 2>&1 &
traffic_pid=$!
/etc/init.d/wmeshd start
get(){ /usr/sbin/cameshd status -native-demand; }
wait_for(){
 want=$1; identity=$2; name=$3
 for i in $(seq 1 130); do
  if json=$(get 2>/dev/null) && [ "$(echo "$json" | jsonfilter -e '@.state')" = "$want" ] && [ "$(echo "$json" | jsonfilter -e '@.peer')" = "$identity" ]; then
    echo "$json" > "$name"; return 0
  fi
  sleep .2
 done
 get || :; logread | grep 'cameshd\|wmeshd' | tail -8; return 1
}
wait_for available "$peer" live.json
ubus call service list '{"name":"wmeshd"}' | jsonfilter -e '@.wmeshd.instances.*.pid' > pids
test "$(wc -l <pids)" -eq 2
wpa_cli -p "$p/wpa" -i sta0 disconnect | grep -qx OK
wait_for unavailable "$peer" gap.json
test -z "$(jsonfilter -i gap.json -e '@.native_service_congestion_advisory')"
wpa_cli -p "$p/wpa" -i sta0 reconnect | grep -qx OK
wait_for available "$peer" returned.json
newpeer=02:00:00:99:00:02
uci set wmesh.global.native_demand_peer="$newpeer"
/etc/init.d/wmeshd restart
wait_for unavailable "$newpeer" replaced.json
test -z "$(jsonfilter -i replaced.json -e '@.native_service_congestion_advisory')"
/etc/init.d/wmeshd stop
sleep 1
get > stopped.json || :
if [ -s stopped.json ]; then test -z "$(jsonfilter -i stopped.json -e '@.native_service_congestion_advisory')"; fi
cat live.json gap.json returned.json replaced.json stopped.json

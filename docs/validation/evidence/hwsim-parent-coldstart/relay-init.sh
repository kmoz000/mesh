#!/bin/sh
# Run inside the disposable leaf namespace. OpenWrt builds the usual service
# JSON, then this fixture launches that exact instance locally because the
# three simulated nodes share one kernel and do not have separate procd PIDs.
set -e
umask 077
profile=$1 net=$2 id=$3 controller=$4 first=$5
cat >/etc/config/wmesh <<CFG
config wmesh 'global'
 option enabled '1'
 option role 'relay'
 option net '$net'
 option id '$id'
 option controller_id '$controller'
 option backhaul_key_file '/etc/wmeshd/net.key'
 option backhaul_ssid 'wmesh-bh'
 option backhaul_radio 'wl-high'
 option backhaul_sta_if 'wmbhsta0'
 option backhaul_bssid '$first'
 option backhaul_freq '2412'
 option backhaul_4addr '1'
 option parent_mode 'capable'
 option parent_root_ip '10.77.0.1'
CFG
[ ! -e /sys/class/net/wmbhsta0 ]
if ip -4 route get 10.77.0.1 >/dev/null 2>&1; then exit 1; fi
echo 'cold_start station_absent=1 route_absent=1 source_option_absent=1'
mkdir -p /usr/sbin
ln -sf "/root/ca-cold-$profile" /usr/sbin/cameshd
set +e
initscript=/etc/init.d/wmeshd
. /lib/functions.sh
. /lib/functions/procd.sh
. "/root/ca-cold-$profile-init"
_procd_ubus_call() { json_dump > /tmp/cold-instance.json; }
procd_open_service wmeshd
start_service || exit 1
procd_close_service
set -e
json_set_namespace '' >/dev/null
json_load "$(cat /tmp/cold-instance.json)"
json_select instances
json_select instance1
json_select env
json_get_keys names
for name in $names; do json_get_var value "$name"; export "$name=$value"; done
json_select ..
json_select command
json_get_keys indices
set --
for i in $indices; do json_get_var arg "$i"; set -- "$@" "$arg"; done
echo "instance_command=$*"
case "$profile" in
 next)
  case " $* " in *" -parent-trial-discover-source "*) ;; *) exit 1 ;; esac
  case " $* " in *" -parent-trial-source-ip "*) exit 1 ;; esac ;;
esac
"$@" >/tmp/wmeshd.log 2>&1 </dev/null &
echo $! >/tmp/run/wmeshd.pid

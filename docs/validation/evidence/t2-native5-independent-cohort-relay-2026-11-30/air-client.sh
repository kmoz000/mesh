#!/bin/sh
set -eu
set +x
umask 077
here=$(pwd -P)
case "$here" in /tmp/camesh-roam-root.??????) ;; *) exit 2;; esac
[ "$(stat -c '%u:%a' "$here")" = 0:700 ]
s=air
sta=csta5
ns=cawcli5
dev=cawlan5
mac=06:03:7f:12:46:46
nspid(){ [ "$(stat -Lc '%d:%i' /var/run/netns/$ns)" = "$(cat "$s/ns-id")" ]; }
positive(){ case "$1" in 0|''|*[!0-9]*) return 1 ;; esac; }
vif(){
 [ "$(cat /sys/class/net/$sta/ifindex)" = "$(cat "$s/ifindex")" ] &&
 [ "$(cat /sys/class/net/$sta/address)" = "$mac" ] &&
 [ "$(basename "$(readlink /sys/class/net/$sta/phy80211)")" = phy2 ]
}
clean(){
 exec 9>"$s/lock"; flock -x 9
 [ ! -e "$s/restored" ] || return 0
 if [ -e /var/run/netns/$ns ]; then
   nspid || return 1
   for pid in $(ip netns pids "$ns"); do
     exe=$(readlink "/proc/$pid/exe" || :)
     case "$exe" in
       "$here/air-echo") [ -s "$s/client.pid" ] && [ "$(cat "$s/client.pid")" = "$pid" ] || return 1;;
       "$here/probe") [ -s "$s/probe.pid" ] && [ "$(cat "$s/probe.pid")" = "$pid" ] || return 1;;
       /bin/busybox) [ -s "$s/udhcpc.pid" ] && [ "$(cat "$s/udhcpc.pid")" = "$pid" ] || return 1;;
       *) return 1;;
     esac
     kill "$pid" 2>/dev/null || :
   done
   ip netns del "$ns"
 fi
 if [ -s "$s/wpa.pid" ]; then
   pid=$(cat "$s/wpa.pid")
   if [ -e "/proc/$pid" ]; then
      [ "$(readlink "/proc/$pid/exe")" = /usr/sbin/wpa_supplicant ] && tr '\0' '\n' <"/proc/$pid/cmdline" | grep -Fxq "$here/$s/station.conf" || return 1
      kill "$pid"; sleep 1
   fi
 fi
 if [ -e /sys/class/net/$sta ]; then
   vif || return 1
   [ ! -L /sys/class/net/$sta/master ]
   iw dev "$sta" del
 fi
 [ ! -e /sys/class/net/$sta ] && [ ! -e /var/run/netns/$ns ] || return 1
 : > "$s/restored"
}
case "$1" in
start|dry)
 [ ! -d "$s" ] && [ ! -e /var/run/netns/$ns ] && [ ! -e /sys/class/net/$sta ] && [ ! -e "/sys/class/net/$dev" ]
 [ "$(stat -c '%u:%a:%s' fronthaul.sae)" = 0:600:49 ]
 [ -z "$(ip -o link | grep -i "$mac" || :)" ]
 [ -z "$(iw dev ath1 station dump | grep '^Station ' || :)" ]
 iw dev ath1 info | grep -Fq 'channel 149 (5745 MHz), width: 80 MHz'
 [ "$(cat /sys/class/net/eth0/carrier)" = 1 ]; ping -c1 -W1 -I 10.98.98.2 10.98.98.1 >/dev/null
 mkdir -m700 "$s"; mkdir -m700 "$s/ctrl"
 nohup sh ./air-client watch </dev/null >"$s/watch.log" 2>&1 & child=$!
 for i in 1 2 3; do [ -e "$s/ready" ] && break; sleep 1; done
 [ "$(cat "$s/ready")" = "$child" ] && kill -0 "$child"
 case "$(ip -4 route get 198.18.88.4)" in *' dev csta5 '*) exit 2;; esac
 trap 'rc=$?; if [ "$rc" != 0 ]; then clean; fi' EXIT
 iw phy phy2 interface add "$sta" type managed
 cat /sys/class/net/$sta/ifindex >"$s/ifindex"
 ip link set "$sta" address "$mac"
 vif

 if [ "$1" = start ]; then
   target=$2
   case "$target" in 0e:03:7f:12:41:41) ;; *) exit 2;; esac
   ip link set "$sta" up
   key=$(cat fronthaul.sae)
   printf 'ctrl_interface=%s/air/ctrl\nupdate_config=0\nsae_pwe=1\npmf=2\nfreq_list=5745\nnetwork={\n ssid="camesh-trial-local"\n bssid=%s\n scan_freq=5745\n freq_list=5745\n key_mgmt=SAE\n proto=RSN\n pairwise=CCMP\n group=CCMP\n ieee80211w=2\n sae_password="%s"\n}\n' "$here" "$target" "$key" >"$s/station.conf"
   unset key
   wpa_supplicant -Dnl80211 -i "$sta" -c "$here/$s/station.conf" -B -P "$here/$s/wpa.pid" >"$s/connect.log" 2>&1
   i=0; while [ "$i" -lt 24 ]; do
     wpa_cli -p "$here/$s/ctrl" -i "$sta" status >"$s/status" || :
     if grep -qx 'wpa_state=COMPLETED' "$s/status" && grep -qx "bssid=$target" "$s/status" && grep -qx 'key_mgmt=SAE' "$s/status"; then break; fi
     sleep 1; i=$((i+1))
   done
   [ "$i" -lt 24 ]
   grep -E '^(wpa_state|freq|key_mgmt|bssid|address)=' "$s/status"
 fi
 [ -z "$(ip -4 route show table all | grep -E '^((local )?198[.]18[.]88[.]|.*src 198[.]18[.]88[.])' || :)" ]
 [ -z "$(ip -o -4 addr | grep -F '198.18.88.' || :)" ]
 ip addr add 198.18.88.2/30 dev "$sta"

 ip -4 route get 198.18.88.1 from 198.18.88.2 | grep -F "dev $sta"
 [ "$(cat /sys/class/net/$sta/mtu)" = 1500 ]
 echo verified_client_mtu_1500
 ;;
 watch) echo "$$" >"$s/ready"; sleep 300; clean ;;
 cleanup) clean ;;
esac

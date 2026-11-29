#!/bin/sh
# Disposable unpinned SAE/PMF station for isolated 2.4 GHz BTM diagnostics.
set -eu
set +x
umask 077
dir=/tmp/ca-btm-sta
sta=csta24
owner=$dir/owner
case "${1:-}" in
arm) token=$(cat /proc/sys/kernel/random/uuid) ;;
watch) token=${2:-} ;;
*) token=$(cat "$owner" 2>/dev/null || true) ;;
esac
owned(){ [ -n "$token" ] && [ -f "$owner" ] && [ "$(cat "$owner")" = "$token" ]; }
ctl(){ wpa_cli -i "$sta" "$@" 2>/dev/null | tail -1; }
cleanup(){
 owned || return 0
 if [ -e /sys/class/net/$sta ]; then
  [ "$(basename "$(readlink /sys/class/net/$sta/phy80211)")" = phy0 ] || return 1
  [ "$(cat /sys/class/net/$sta/address)" = 06:03:7f:12:83:83 ] || return 1
  ip -4 addr del 198.18.88.2/30 dev "$sta" 2>/dev/null || true
  wpa_cli -g /var/run/wpa_supplicantglobal raw 'IFNAME=csta24 REMOVE_NETWORK all' >/dev/null 2>&1 || true
  wpa_cli -g /var/run/wpa_supplicantglobal raw 'INTERFACE_REMOVE csta24' >/dev/null 2>&1 || true
  iw dev "$sta" del
 fi
 rm -f "$owner"
 echo restored
}
case "${1:-}" in
arm)
 [ ! -e "$dir" ] && [ ! -e /sys/class/net/$sta ]
 [ "$(iw dev ath0 info | sed -n 's/.*channel \([0-9]*\) (\([0-9]*\) MHz).*/\2/p')" = 2417 ]
 [ -z "$(ip -4 route show 198.18.88.0/30)" ]
 [ "$(stat -c '%u:%a:%s' /tmp/ca-btm.sae)" = 0:600:49 ]
 mkdir -m 700 "$dir"
 echo "$token" > "$owner"
 nohup sh "$0" watch "$token" >"$dir/watch.log" 2>&1 </dev/null & echo $! >"$dir/watch.pid"
 echo armed
 ;;
start)
 sh "$0" prepare
 sh "$0" associate
 ;;
prepare)
 owned
 iw phy phy0 interface add "$sta" type managed
 ip link set "$sta" address 06:03:7f:12:83:83
 ip link set "$sta" up
 add_cmd=$(printf 'INTERFACE_ADD csta24\t\tnl80211\t/var/run/wpa_supplicant')
 [ "$(wpa_cli -g /var/run/wpa_supplicantglobal raw "$add_cmd" | tail -1)" = OK ]
 echo prepared
 ;;
associate)
 owned
 [ -e /sys/class/net/$sta ]
 id=$(ctl add_network)
 case "$id" in ''|*[!0-9]*) exit 1;; esac
 [ "$(ctl set_network "$id" ssid '"camesh-trial-local"')" = OK ]
 [ "$(ctl set_network "$id" key_mgmt SAE)" = OK ]
 key=$(cat /tmp/ca-btm.sae)
 [ "${#key}" = 48 ]
 printf 'SET_NETWORK %s sae_password "%s"\nQUIT\n' "$id" "$key" | wpa_cli -i "$sta" >/dev/null 2>&1
 unset key
 [ "$(ctl set_network "$id" ieee80211w 2)" = OK ]
 [ "$(ctl set_network "$id" pairwise CCMP)" = OK ]
 [ "$(ctl set_network "$id" group CCMP)" = OK ]
 [ "$(ctl set_network "$id" scan_freq 2417)" = OK ]
 [ "$(ctl set_network "$id" freq_list 2417)" = OK ]
 [ "$(ctl set sae_pwe 1)" = OK ]
 [ "$(ctl enable_network "$id")" = OK ]
 i=0
 while [ "$i" -lt 12 ]; do
  wpa_cli -i "$sta" status 2>/dev/null | grep -qx 'wpa_state=COMPLETED' && break
  sleep 1; i=$((i+1))
 done
 [ "$i" -lt 12 ]
 ip addr add 198.18.88.2/30 dev "$sta"
 wpa_cli -i "$sta" status | grep -E '^(wpa_state|bssid|freq|key_mgmt|address)='
 ;;
status)
 owned
 wpa_cli -i "$sta" status | grep -E '^(wpa_state|bssid|freq|key_mgmt|address)='
 ;;
cleanup) cleanup ;;
watch)
 sleep 55
 cleanup
 ;;
*) exit 2 ;;
esac

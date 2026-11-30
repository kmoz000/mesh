#!/bin/sh
set -eu
p=$(pwd -P)
case "$p" in /tmp/ca-native-procd.*) ;; *) exit 2;; esac
umask 077
ns=ca-native-peer
if [ "${1:-}" = down ]; then
 for name in sta ap; do
  [ ! -f "$p/$name.pid" ] || kill "$(cat "$p/$name.pid")" 2>/dev/null || :
 done
 if ip netns list | awk '{print $1}' | grep -qx "$ns"; then
  for n in $(ip netns pids "$ns"); do kill "$n" 2>/dev/null || :; done
  ip netns del "$ns"
 fi
 ip addr del 198.19.88.1/30 dev ap0 2>/dev/null || :
 ip link set ap0 down
 rm -f "$p/ap.conf" "$p/sta.conf" "$p/ap.pid" "$p/sta.pid"
 exit 0
fi
test "$(cat /sys/class/net/ap0/operstate)" = down
test "$(cat /sys/class/net/sta0/operstate)" = down
test -z "$(ip netns list)"
sta_phy=$(basename "$(readlink -f /sys/class/net/sta0/phy80211)")
peer=$(cat /sys/class/net/sta0/address)
printf '%s\n' "$peer" >"$p/peer"
trap 'sh "$p/radio.sh" down' EXIT
ip netns add "$ns"
iw phy "$sta_phy" set netns name "$ns"
key=$(head -c32 /dev/urandom | hexdump -ve '1/1 "%02x"')
cat >"$p/ap.conf" <<AP
interface=ap0
driver=nl80211
ctrl_interface=$p/hap
ssid=ca-native-procd
hw_mode=g
channel=1
wpa=2
wpa_key_mgmt=SAE
sae_password=$key
sae_pwe=1
rsn_pairwise=CCMP
ieee80211w=2
ieee80211n=1
wmm_enabled=1
AP
cat >"$p/sta.conf" <<STA
ctrl_interface=$p/wpa
sae_pwe=1
network={
 ssid="ca-native-procd"
 key_mgmt=SAE
 sae_password="$key"
 ieee80211w=2
 scan_freq=2412
}
STA
hostapd -B -P "$p/ap.pid" "$p/ap.conf" >"$p/ap-start" 2>&1
ip netns exec "$ns" wpa_supplicant -B -P "$p/sta.pid" -Dnl80211 -i sta0 -c "$p/sta.conf" >"$p/sta-start" 2>&1
for i in $(seq 1 60); do wpa_cli -p "$p/wpa" -i sta0 status | grep -qx 'wpa_state=COMPLETED' && break; sleep .2; done
wpa_cli -p "$p/wpa" -i sta0 status | grep -E '^(wpa_state|bssid|key_mgmt|pmf)=' | tee "$p/association"
grep -qx 'key_mgmt=SAE' "$p/association"
ip addr add 198.19.88.1/30 dev ap0
ip netns exec "$ns" ip addr add 198.19.88.2/30 dev sta0
ping -q -I 198.19.88.1 -c3 -W1 198.19.88.2
trap - EXIT

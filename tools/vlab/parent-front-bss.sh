#!/bin/sh
# Called by parent-pair-admission.sh inside a disposable hwsim guest only.
set -eu
src=$1 station_idx=$2
s=/tmp/camesh-split-wds-join
[ ! -e "$s" ] && [ -d "$src" ] && [ ! -e /usr/sbin/cfg80211tool_mesh ] && [ ! -e /usr/sbin/cfg80211tool ]
for d in /sys/class/ieee80211/*; do [ "$(basename "$(readlink -f "$d/device/driver")")" = mac80211_hwsim ]; done
mkdir -m700 "$s" "$s/run"
for f in front front-bss root-ap ap-child cameshd bridges; do cp "$src/$f" "$s/$f"; chmod 700 "$s/$f"; done
# Vendor ioctls are absent on hwsim. Only their setting/readback pair is
# a fixture; hostapd, AP sockets, kernel link state and forwarding are live.
for t in cfg80211tool cfg80211tool_mesh; do
	cat >"/usr/sbin/$t" <<'EOF'
#!/bin/sh
set -eu
n=$1 field=$2
case "$n" in ath[4-9]|ath[12][0-9]|ath3[01]) :;; *) exit 1;; esac
d=/var/run/wmeshd-root-ap-$n
[ -f "$d/ifindex" ] && [ "$(cat "$d/ifindex")" = "$(cat /sys/class/net/"$n"/ifindex)" ]
case "$field" in get_*) key=${field#get_}; echo "$n $field:$(cat /tmp/camesh-split-wds-join/run/"$n.$key")";;
wds|map|MapBSSType) echo "$3" >"/tmp/camesh-split-wds-join/run/$n.$field";; *) exit 1;; esac
EOF
	chmod 700 "/usr/sbin/$t"
done
. "$s/bridges"
. "$s/front"
cat /proc/sys/kernel/random/boot_id >"$s/run/boot"
echo 02:ca:85:01:00:01 >"$s/run/br-a24w.mac"
echo 02:ca:85:02:00:01 >"$s/run/br-b24w.mac"
join_empty && make_bridges
cleanup(){
	: >"$s/run/front-stop"
	[ -z "${owner:-}" ] || wait "$owner" || :
	if [ -n "${leaf_pid:-}" ]; then kill "$leaf_pid" 2>/dev/null || :; wait "$leaf_pid" || :; fi
	[ ! -e /sys/class/net/ca-front-leaf ] || iw dev ca-front-leaf del
	if [ -e /var/run/netns/cafront-end ]; then ip netns del cafront-end; fi
	[ ! -e /sys/class/net/br-fleaf ] || ip link del br-fleaf
	for x in 87 88; do
		[ ! -e /var/run/netns/cafr-bss$x ] || ip netns del cafr-bss$x
	done
	for i in $(seq 16); do join_clean && break; sleep .1; done
	join_empty || return 1
	echo all_private_aps_station_and_bridges_restored
	rm -f /usr/sbin/cfg80211tool /usr/sbin/cfg80211tool_mesh
}
trap cleanup EXIT
trap 'exit 1' TERM INT HUP
cat /root/bhpsk >"$s/sae"; chmod 600 "$s/sae"
echo 1 >"$s/front-service"; echo 1 >"$s/run/front-transmit"
echo '02:ca:32:51:02:04 02:ca:32:51:02:05 02:ca:32:51:02:02 02:ca:32:51:02:06' >"$s/local-service"
echo "02:ca:32:51:01:04 02:ca:32:51:01:01 $(( $(cut -d. -f1 /proc/uptime)+62 ))" >"$s/join"
test "$(cat /sys/class/net/cawds25/ifindex)" = "$station_idx"
sh -ec 's=$1; . "$s/front"; front_start' sh "$s" >"$s/run/orchestrator.log" 2>&1 & owner=$!
for i in $(seq 100); do [ ! -f "$s/run/front-service-ready" ] || break; kill -0 "$owner" 2>/dev/null || break; sleep .1; done
if ! test -s "$s/run/front-service-ready"; then
	for f in front-bss.log front-a.log front-b.log front-holder.log orchestrator.log; do test ! -f "$s/run/$f" || tail -8 "$s/run/$f"; done
	exit 1
fi
cat "$s/run/front-service-ready"
for n in $(sed -n 's/^[ab]_ifname=//p' "$s/run/front-service-ready"); do
	iw dev "$n" info | grep -E 'type AP|channel 149'
	hostapd_cli -p /var/run/hostapd-wifi1 -i "$n" status | grep -E '^state=|^freq=|^bssid\[0\]='
done
iw dev cawds25 link | grep -F 'Connected to 02:ca:32:51:01:01'
echo both_protected_front_bsses_enabled

# The AP host and the behind-leaf endpoint are separated by a real WDS hop.
# The ordinary WPA client shares the peer AP's PHY and retains one MAC.
leaf=02:ca:32:51:03:07; endpoint=02:ca:32:51:03:08
peerphy=$(basename "$(readlink /sys/class/net/catestap/phy80211)")
iw phy "$peerphy" interface add ca-front-leaf type managed addr "$leaf" 4addr on
ip link set ca-front-leaf up
ip link add br-fleaf type bridge
ip link set br-fleaf up
ip netns add cafront-end
ip link add cafr-port type veth peer name cafr-end
ip link set cafr-end netns cafront-end
ip netns exec cafront-end ip link set cafr-end address "$endpoint"
ip netns exec cafront-end ip link set cafr-end up
ip link set cafr-port master br-fleaf
ip link set cafr-port up
for row in "br-a24w 87" "br-b24w 88"; do
	set -- $row
	ip netns add "cafr-bss$2"
	ip link add "cafr-u$2" type veth peer name "cafr-e$2"
	ip link set "cafr-u$2" master "$1"
	ip link set "cafr-u$2" up
	ip link set "cafr-e$2" netns "cafr-bss$2"
	ip netns exec "cafr-bss$2" ip link set "cafr-e$2" up
	ip netns exec "cafr-bss$2" ip addr add "198.18.$2.1/30" dev "cafr-e$2"
	ip netns exec cafront-end ip addr add "198.18.$2.2/30" dev cafr-end
done
echo "$leaf $endpoint" >"$s/run/front-leaf"
a=$(sed -n 's/^a_bssid=//p' "$s/run/front-service-ready")
b=$(sed -n 's/^b_bssid=//p' "$s/run/front-service-ready")
cat >"$s/run/test-leaf.conf" <<EOF
ctrl_interface=$s/run/test-ctrl
sae_pwe=1
network={
 ssid="ca-split-wds"
 key_mgmt=SAE
 ieee80211w=2
 pairwise=CCMP
 multi_ap_backhaul_sta=1
 scan_freq=5745
 bssid=$a
 sae_password="$(cat "$s/sae")"
}
EOF
wpa_supplicant -Dnl80211 -i ca-front-leaf -c "$s/run/test-leaf.conf" >"$s/run/test-sta.log" 2>&1 & leaf_pid=$!
for row in "a $a 87" "b $b 88"; do
	set -- $row
	if [ "$1" = b ]; then
		ip link set ca-front-leaf nomaster
		wpa_cli -p "$s/run/test-ctrl" -i ca-front-leaf disconnect | grep -Fx OK
		wpa_cli -p "$s/run/test-ctrl" -i ca-front-leaf bssid 0 "$b" | grep -Fx OK
		wpa_cli -p "$s/run/test-ctrl" -i ca-front-leaf reconnect | grep -Fx OK
	fi
	for i in $(seq 70); do
		st=$(wpa_cli -p "$s/run/test-ctrl" -i ca-front-leaf status 2>/dev/null || :)
		echo "$st" | grep -Fxq "bssid=$2" && echo "$st" | grep -Fxq 'wpa_state=COMPLETED' && break
		sleep .1
	done
	echo "$st" | grep -Fx 'wpa_state=COMPLETED'
	ip link set ca-front-leaf master br-fleaf
	iw dev ca-front-leaf link | grep -F "Connected to $2"
	ip netns exec cafront-end ping -I "198.18.$3.2" -c2 -W1 "198.18.$3.1" | grep ' 0% packet loss'
	sh "$s/front-bss" verify "$1" "$leaf" "$endpoint"
done
echo same_leaf_forwarded_through_each_distinct_front_ap

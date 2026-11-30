#!/bin/sh
# Guest fixture: a single root IP service and two independent wireless paths.
set -eu
d=/tmp/vlab-mlo
ap=wm-mlo-ap
sta=wm-mlo-sta
service=198.18.78.1
host_route_flag=''
case "${1:-}" in
    up-host|run-host) service=198.18.87.1; host_route_flag='-service-host-route' ;;
esac
ns() { space=$1;shift; ip netns exec "$space" "$@"; }
setup() {
	MLO_STANDBY=1 sh /root/mlo-survivor.sh up
	set -- $(ls /sys/class/ieee80211 | sort -V); [ "$#" -eq 2 ]
	for space in "$ap" "$sta"; do
		phy=$1; shift
		iw phy "$phy" set netns name "$space"
		ns "$space" iw phy "$phy" interface add single0 type managed
	done
	ns "$ap" ip link add br-svc type bridge
	ns "$ap" ip link set br-svc up
	ns "$ap" ip addr del 198.18.78.1/30 dev mld0
	ns "$ap" ip link set mld0 master br-svc
	ns "$ap" ip addr add 198.18.78.1/30 dev br-svc
	ns "$ap" ip addr add 198.18.79.1/30 dev br-svc
	cat > "$d/backup-ap.conf" <<CONF
interface=single0
driver=nl80211
bridge=br-svc
ctrl_interface=$d/backup-ap
ssid=vlab-independent
hw_mode=g
channel=11
wpa=2
wpa_key_mgmt=SAE
wpa_passphrase=vlab-local-example
sae_pwe=1
rsn_pairwise=CCMP
ieee80211w=2
CONF
	ns "$ap" hostapd -B "$d/backup-ap.conf"
	cat > "$d/backup-sta.conf" <<CONF
ctrl_interface=$d/backup-sta
sae_pwe=1
network={
 ssid="vlab-independent"
 key_mgmt=SAE
 psk="vlab-local-example"
 ieee80211w=2
 scan_freq=2462
}
CONF
	ns "$sta" wpa_supplicant -B -D nl80211 -i single0 -c "$d/backup-sta.conf"
	for i in $(seq 1 80); do wpa_cli -p "$d/backup-sta" -i single0 status | grep -qx 'wpa_state=COMPLETED' && break; sleep .1; done
	wpa_cli -p "$d/backup-sta" -i single0 status | grep -qx 'key_mgmt=SAE'
	ns "$sta" ip addr add 198.18.79.2/30 dev single0
	if [ -n "$host_route_flag" ]; then
		ns "$ap" ip addr add "$service/32" dev br-svc
		ns "$ap" ip link add mg-ap type veth peer name mg-sta
		ns "$ap" ip link set mg-sta netns "$sta"
		ns "$ap" ip link set mg-ap up
		ns "$sta" ip link set mg-sta up
		ns "$ap" ip addr add 192.0.2.1/30 dev mg-ap
		ns "$sta" ip addr add 192.0.2.2/30 dev mg-sta
		ns "$sta" ip route add default via 192.0.2.1 dev mg-sta
		ns "$sta" ip route add "$service/32" via 198.18.78.1 dev mld0 metric 100
	else
		ns "$sta" ip route add default via 198.18.78.1 dev mld0 metric 100
	fi
	ns "$sta" ip rule add from 198.18.79.2 table 210
	ns "$sta" ip route add table 210 198.18.79.0/30 dev single0
	ns "$sta" ip route add table 210 "$service/32" via 198.18.79.1 dev single0
	ns "$ap" /usr/sbin/uhttpd -f -h /www -p "$service:8080" > "$d/service.log" 2>&1 </dev/null &
	ns "$sta" ip route get "$service" from 198.18.78.2
	ns "$sta" ip route get "$service" from 198.18.79.2
	ns "$sta" ping -q -c 1 -W 1 -I 198.18.78.2 "$service"
	ns "$sta" ping -q -c 1 -W 1 -I 198.18.79.2 "$service"
}
run() {
	ns "$sta" /root/t2-probe -source 198.18.78.2 -target "$service" -interval 50ms -duration 15s -wait 1s -output "$d/recovery.json" &
	observer=$!
	: > "$d/recovery.log"
	ns "$sta" /root/cameshd backhaul service-fallback -mlo mld0 -single single0 -address 198.18.78.2/30 -gateway 198.18.78.1 -standby-source 198.18.79.2 -service "$service:8080" $host_route_flag -duration 12s > "$d/recovery.log" 2>&1 &
	guard=$!
	for i in $(seq 1 30); do
		grep -q baseline_verified "$d/recovery.log" && break
		sleep .1
	done
	grep -q baseline_verified "$d/recovery.log" || { cat "$d/recovery.log"; return 1; }
	sleep 2
	printf 'fault_uptime '; cat /proc/uptime
	hostapd_cli -p "$d/ctrl1" -i mld0_link1 raw DISABLE
	wait "$guard" || { cat "$d/recovery.log"; wait "$observer"; return 1; }
	cat "$d/recovery.log"
	printf 'verified_uptime '; cat /proc/uptime
	wait "$observer"
	hostapd_cli -p "$d/ctrl1" -i mld0_link1 raw STATUS | grep '^state='
	wpa_cli -p "$d/sta" -i mld0 status | grep -E '^(wpa_state|ap_mld_addr)='
	ns "$sta" ip route get "$service" from 198.18.78.2
	ns "$sta" ip -4 addr show dev single0
	if [ -n "$host_route_flag" ]; then
		ns "$sta" ip route get "$service" from 198.18.78.2 | grep -q 'dev single0 '
		ns "$sta" ip -4 route show default | awk '$1 == "default" && $2 == "via" && $3 == "192.0.2.1" && $4 == "dev" && $5 == "mg-sta" { ok++ } END { exit !(ok == 1 && NR == 1) }'
		ns "$sta" ping -q -I 192.0.2.2 -c 3 -W 1 192.0.2.1
	fi
}
case "$1" in up|up-host) setup ;; run|run-host) run ;; *)exit 2;; esac

#!/bin/sh
# Guest fixture. The caller owns a disposable OpenWrt VM and its hwsim module.
set -eu
D=/tmp/vlab-client-roam
A=wr-root; B=wr-relay; S=wr-client
ns() { netns=$1; shift; ip netns exec "$netns" "$@"; }
hap() { name=$1; shift; hostapd_cli -p "$D/$name.ctrl" -i ap0 "$@"; }
wpa() { wpa_cli -p "$D/sta.ctrl" -i sta0 "$@"; }
bssid() { ns "$1" cat /sys/class/net/ap0/address; }
marker() { awk '{printf "%.0f\n",$1*1000}' /proc/uptime; }

down_roam() {
	for name in "$A" "$B" "$S"; do
		if ip netns list | awk '{print $1}' | grep -qx "$name"; then
			for proc in $(ip netns pids "$name"); do kill "$proc" 2>/dev/null || true; done
			ip netns del "$name"
		fi
	done
}
setup_roam() {
	down_roam
	mkdir -p "$D"; chmod 700 "$D"; umask 077
	rmmod mac80211_hwsim 2>/dev/null || true
	insmod mac80211_hwsim radios=3
	set -- $(ls /sys/class/ieee80211 | sort -V)
	[ "$#" -eq 3 ]
	for name in "$A" "$B" "$S"; do
		phy=$1; shift
		ip netns add "$name"
		iw phy "$phy" set netns name "$name"
		ns "$name" ip link set lo up
		ns "$name" iw phy "$phy" interface add radio0 type managed
		printf '%s %s\n' "$name" "$phy"
	done
	ip link add wroot type veth peer name wrelay
	ip link set wroot netns "$A"; ip link set wrelay netns "$B"
	cat > "$D/observe" <<'SCRIPT'
#!/bin/sh
case "$*" in
	*BSS-TM-RESP*|*AP-STA-CONNECTED*|*AP-STA-DISCONNECTED*)
		awk -v ap="$VLAB_ROAM_AP" -v msg="$*" '{printf "%.0f %s %s\n",$1*1000,ap,msg}' /proc/uptime >> /tmp/vlab-client-roam/ap-events
		;;
esac
SCRIPT
	chmod 700 "$D/observe"
	: > "$D/ap-events"
	for name in "$A" "$B"; do
		[ "$name" = "$A" ] && port=wroot || port=wrelay
		ns "$name" ip link add br-mesh type bridge
		ns "$name" ip link set br-mesh up
		ns "$name" ip link set "$port" master br-mesh
		ns "$name" ip link set "$port" up
		ns "$name" ip link set radio0 name ap0
		cat > "$D/$name.conf" <<CONFIG
interface=ap0
driver=nl80211
bridge=br-mesh
ctrl_interface=$D/$name.ctrl
ssid=vlab-roam
hw_mode=g
channel=1
ieee80211n=1
wmm_enabled=1
wpa=2
wpa_key_mgmt=SAE
sae_password=vlab-local-sim-only
sae_pwe=1
rsn_pairwise=CCMP
ieee80211w=2
bss_transition=1
rrm_neighbor_report=1
CONFIG
		ns "$name" hostapd -B -P "$D/$name.pid" "$D/$name.conf"
		ns "$name" env VLAB_ROAM_AP="$name" hostapd_cli -p "$D/$name.ctrl" -i ap0 -a "$D/observe" -B
	done
	# Provision each AP with its peer's observed neighbor report.
	for name in "$A" "$B"; do
		[ "$name" = "$A" ] && peer=$B || peer=$A
		peer_mac=$(bssid "$peer")
		record=$(hap "$peer" show_neighbor | awk -v addr="$peer_mac" '$1==addr && $2 ~ /^ssid=[0-9a-f]+$/ && $3 ~ /^nr=[0-9a-f]+$/ {print $1,$2,$3}')
		[ -n "$record" ]
		hap "$name" set_neighbor $record | grep -qx OK
		hap "$name" show_neighbor | grep -Fxq "$record"
	done
	ns "$A" ip addr add 198.18.40.1/24 dev br-mesh
	ns "$S" ip link set radio0 name sta0
	# Establish a reproducible starting AP. Release the BSSID pin before BTM.
	cat > "$D/sta.conf" <<CONFIG
ctrl_interface=$D/sta.ctrl
sae_pwe=1
network={
	ssid="vlab-roam"
	key_mgmt=SAE
	psk="vlab-local-sim-only"
	ieee80211w=2
	scan_freq=2412
	bssid=$(bssid "$A")
}
CONFIG
	ns "$S" wpa_supplicant -B -D nl80211 -i sta0 -c "$D/sta.conf"
	ns "$S" ip addr add 198.18.40.2/24 dev sta0
	for tick in $(seq 1 100); do wpa status | grep -qx 'wpa_state=COMPLETED' && break; sleep .1; done
	wpa status | grep -qx 'wpa_state=COMPLETED'
	wpa bssid 0 00:00:00:00:00:00 | grep -qx OK
	wpa scan freq=2412 >/dev/null
	for tick in $(seq 1 60); do wpa scan_results | grep -Fq "$(bssid "$B")" && break; sleep .1; done
	wpa scan_results | grep -Fq "$(bssid "$B")"
	ns "$S" ip route get 198.18.40.1 from 198.18.40.2
	ns "$S" ping -q -I 198.18.40.2 -c 1 -W 2 198.18.40.1
}

auth() {
	name=$1; expected=$2; station=$3
	status=$(wpa status)
	printf '%s\n' "$status" | grep -qx "bssid=$expected" &&
	printf '%s\n' "$status" | grep -qx 'wpa_state=COMPLETED' &&
	printf '%s\n' "$status" | grep -qx 'key_mgmt=SAE' &&
	printf '%s\n' "$status" | grep -qx 'pmf=2' &&
	hap "$name" sta "$station" | awk '/^flags=/{if (index($0,"[AUTHORIZED]") && index($0,"[MFP]")) ok=1} END{exit !ok}'
}

service_reply() {
	ns "$S" /usr/bin/ping -n -I 198.18.40.2 -c 1 -W 1 198.18.40.1 >/dev/null
}

trials() {
	dispatch=${1:-hostapd}
	case "$dispatch" in hostapd|cameshd) ;; *) exit 2 ;; esac
	orig=$(bssid "$A"); peer=$(bssid "$B"); sta=$(ns "$S" cat /sys/class/net/sta0/address)
	printf 'IDENTITY %s %s %s\n' "$orig" "$peer" "$sta"
	: > "$D/events"
	: > "$D/dispatch.log"
	: > "$D/ap-events"
	rm -f "$D/traffic.json"
	ns "$S" /root/t2-probe -interface sta0 -source 198.18.40.2 -target 198.18.40.1 -interval 50ms -duration 60s -wait 1s -output "$D/traffic.json" > "$D/probe.log" 2>&1 &
	probe=$!
	sleep .5
	from=$A; to=$B; source=$orig; target=$peer
	for count in $(seq 1 10); do
		auth "$from" "$source" "$sta" || { echo "preauthentication failed $count"; break; }
		if ! service_reply; then echo "pre-request service unavailable at attempt $count"; break; fi
		start=$(marker)
		out="$D/dispatch.$count.stdout"; err="$D/dispatch.$count.stderr"
		ack=FAIL
		if [ "$dispatch" = cameshd ]; then
			if ns "$from" /root/cameshd client-roam -socket "$D/$from.ctrl/ap0" -station "$sta" -target "$target" > "$out" 2> "$err"; then ack=OK; fi
		else
			if hap "$from" bss_tm_req "$sta" pref=1 abridged=1 "neighbor=$target,0x00000007,81,1,7,0301ff" > "$out" 2> "$err" && grep -qx OK "$out"; then ack=OK; fi
		fi
		printf '%s %s %s %s stdout=%s stderr=%s\n' "$count" "$source" "$target" "$ack" "$(cat "$out")" "$(cat "$err")" >> "$D/dispatch.log"
		result=timeout
		while [ "$(marker)" -lt "$((start + 5000))" ]; do
			if auth "$to" "$target" "$sta"; then result=authorized; break; fi
			sleep .045
		done
		finish=$(marker)
		reachable=0
		if [ "$result" = authorized ]; then
			for tick in 1 2 3; do
				if service_reply; then reachable=$(marker); break; fi
			done
		fi
		printf '%s %s %s %s %s %s %s %s\n' "$count" "$source" "$target" "$start" "$finish" "$ack" "$result" "$reachable" >> "$D/events"
		[ "$result" = authorized ] || continue
		next=$from; from=$to; to=$next
		next=$source; source=$target; target=$next
		sleep .3
	done
	wait "$probe"
	ns "$S" ip route get 198.18.40.1 from 198.18.40.2
	cat "$D/events"
}

# Change the serving simulated transmitter's power while keeping the target
# AP constant. The measured command discovers the candidate from hostapd.
quality() {
	from=$A; to=$B
	sta=$(ns "$S" cat /sys/class/net/sta0/address)
	auth "$from" "$(bssid "$from")" "$sta" || { from=$B; to=$A; }
	auth "$from" "$(bssid "$from")" "$sta"
	for node in "$A" "$B"; do ns "$node" iw dev ap0 set txpower auto; done
	eval_roam() { ns "$from" /root/cameshd client-roam -socket "$D/$from.ctrl/ap0" -station "$sta" -min-gain-db 6; }
	result=$(eval_roam); echo "$result"
	echo "$result" | grep -q '^decision=hold '
	auth "$from" "$(bssid "$from")" "$sta"
	start=$(marker)
	ns "$from" iw dev ap0 set txpower fixed 0
	trap 'ns "$from" iw dev ap0 set txpower auto' EXIT
	result=$(eval_roam); echo "$result"
	echo "$result" | grep -q '^hostapd_accepted=true '
	while [ "$(marker)" -lt "$((start+6000))" ]; do
		if auth "$to" "$(bssid "$to")" "$sta" && service_reply; then
			echo "target=$(bssid "$to") authorized=true service_reply=true elapsed_ms=$(($(marker)-start))"
			return
		fi
		sleep .05
	done
	echo "target authorization or end-to-end service timeout" >&2
	return 1
}

case "${1:-}" in
	up) setup_roam ;;
	down) down_roam ;;
	run) trials "${2:-hostapd}" ;;
 quality) quality ;;
	*) exit 2 ;;
esac

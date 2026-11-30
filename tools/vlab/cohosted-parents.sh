#!/bin/sh
# Dedicated, disposable OpenWrt hwsim VM only. Namespaces P and Q model the
# two physical hosts. E is a veth-only service endpoint attached to root C.
set -eu
stage=${CA_PARENT_STAGE:-/tmp/camesh-four-parent}
roles="C A B L"
CID=c0000000000000000000000000000001
AID=a0000000000000000000000000000002
BID=b0000000000000000000000000000003
LID=d0000000000000000000000000000004
net=574d534801020504
front_ssid=ca-parent-front
# Each logical parent advertises compatibility using its actual configured
# backhaul SSID. All three fixture APs share SAE/PMF; their bands separate them.
key=$(printf '5c%.0s' $(seq 32))
rolecmd(){ r=$1; shift; nsenter -m -n -t "$(cat "$stage/$r/pid")" "$@"; }
host(){ n=$1; shift; ip netns exec "cap4$n" "$@"; }
waitcmd()( limit=$1; shift; i=0; until "$@" >/dev/null 2>&1; do i=$((i+1)); [ "$i" -lt "$limit" ] || return 1; sleep .2; done; )
cleanup(){
	for r in $roles; do
		[ -s "$stage/$r/pid" ] || continue
		holder=$(cat "$stage/$r/pid")
		mnt=$(readlink "/proc/$holder/ns/mnt") || continue
		for path in /proc/[0-9]*/ns/mnt; do
			[ "$(readlink "$path" 2>/dev/null)" = "$mnt" ] || continue
			p=${path#/proc/}; p=${p%%/*}; kill -TERM "$p" 2>/dev/null || true
		done
	done
	for n in E P Q; do
		[ -e "/var/run/netns/cap4$n" ] || continue
		for p in $(ip netns pids "cap4$n"); do kill -KILL "$p" 2>/dev/null || true; done
		ip netns del "cap4$n"
	done
	rmmod mac80211_hwsim 2>/dev/null || true
}
logical(){
	r=$1 h=$2
	mkdir -m 700 "$stage/$r" "$stage/$r/run"
	host "$h" unshare --mount --propagation private sh -ec '
		mount --bind "$1/run" /var/run
		echo $$ >"$1/pid"
		exec sleep 900' sh "$stage/$r" </dev/null >"$stage/$r/holder.log" 2>&1 &
	waitcmd 25 test -s "$stage/$r/pid"
}
bridge_(){
	h=$1 br=$2 mac=$3
	host "$h" ip link add "$br" type bridge
	host "$h" ip link set "$br" address "$mac"
	host "$h" ip link set "$br" up
}
ap(){
	r=$1 phy=$2 vif=$3 br=$4 band=$5 channel=$6
	rolecmd "$r" iw phy "$phy" interface add "$vif" type __ap
	rolecmd "$r" sh -ec '
		vif=$1 phy=$2 br=$3 band=$4 channel=$5 ssid=$6
		umask 077
		dir=/var/run/wmeshd-root-ap
		[ "$vif" = wmbh0 ] || dir=$dir-$vif
		mkdir -m 700 "$dir"
		echo "$phy:$vif" >"$dir/owner"
		cat >"$dir/hostapd.conf" <<CONF
interface=$vif
driver=nl80211
bridge=$br
ctrl_interface=/var/run/hostapd-$phy
ssid=$ssid
hw_mode=$band
channel=$channel
wpa=2
wpa_key_mgmt=SAE
rsn_pairwise=CCMP
ieee80211w=2
sae_pwe=2
sae_password=$(cat /root/bhpsk)
wds_sta=1
wds_bridge=$br
CONF
		hostapd -B "$dir/hostapd.conf"
	' sh "$vif" "$phy" "$br" "$band" "$channel" "$front_ssid" >"$stage/$r/ap.log" 2>&1
}
agent_(){
	r=$1 id=$2 octet=$3 dev=$4 sta=$5 br=$6 bssid=$7 freq=$8; shift 8
	rolecmd "$r" wpa_supplicant -B -g /var/run/wpa_supplicantglobal >"$stage/$r/wpa.log" 2>&1
	printf '%s\n' "$key" >"$stage/$r/mesh.key"
	printf "$octet%.0s" $(seq 32) >"$stage/$r/control.key"; echo >>"$stage/$r/control.key"
	rolecmd "$r" env WMESH_AP_MODE=relay WMESH_BACKHAUL_SSID="$front_ssid" WMESH_BACKHAUL_RADIO="$dev" \
		WMESH_BACKHAUL_STA_IF="$sta" WMESH_BACKHAUL_4ADDR=1 WMESH_BACKHAUL_FREQ="$freq" \
		WMESH_BACKHAUL_BSSID="$bssid" WMESH_BACKHAUL_KEY_FILE="$stage/$r/mesh.key" \
		"$elf" agent -net "$net" -id "$id" -controller-id "$CID" -key-id 1 -key-file "$stage/$r/control.key" \
		-protocol-v3-experimental -control-interface "$br" -status "$stage/$r/status" "$@" >"$stage/$r/daemon.log" 2>&1 </dev/null &
	waitcmd 100 rolecmd "$r" sh -ec "iw dev '$sta' link | grep -Fi 'Connected to $bssid'"
	rolecmd "$r" ip link set "$sta" master "$br"
	echo "agent=$r uplink=$sta parent=$bssid"
}
authorized(){
	r=$1 phy=$2 vif=$3 mac=$4
	rolecmd "$r" hostapd_cli -p "/var/run/hostapd-$phy" -i "$vif" sta "$mac" |
		grep '^flags=' | grep -F '[MFP]' | grep -F '[AUTHORIZED]'
}
if [ "${1:-}" = down ]; then [ -f "$stage/guest-owned" ] && cleanup; exit; fi
elf=${1:?absolute guest cameshd ELF path}
[ -x "$elf" ] && [ -x /root/wmesh-measure-endpoint ]
[ ! -e "$stage" ]
for n in P Q E; do test ! -e "/var/run/netns/cap4$n"; done
# Only simulated PHYs may be removed or moved.
for p in /sys/class/ieee80211/*; do
	[ -e "$p" ] || continue
	case "$(readlink -f "$p/device")" in */mac80211_hwsim/*) ;; *) echo "non-hwsim radio $p"; exit 1;; esac
done
umask 077; mkdir -m700 "$stage"; echo guest >"$stage/guest-owned"
trap 'cleanup' EXIT
[ ! -e /sys/module/mac80211_hwsim ] || rmmod mac80211_hwsim
insmod mac80211_hwsim radios=4
sleep 1
set -- $(ls /sys/class/ieee80211 | sort -V)
[ "$#" = 4 ]; p_up=$1 p_front=$2 q_up=$3 q_leaf=$4
for n in P Q E; do ip netns add "cap4$n"; host "$n" ip link set lo up; done
for p in "$p_up" "$p_front"; do iw phy "$p" set netns name cap4P; done
for p in "$q_up" "$q_leaf"; do iw phy "$p" set netns name cap4Q; done
logical A P; logical B P; logical C Q; logical L Q
bridge_ P br-a 02:ca:77:00:00:0a
bridge_ P br-b 02:ca:77:00:00:0b
bridge_ Q br-c 02:ca:77:00:00:0c
bridge_ Q br-l 02:ca:77:00:00:0d
host Q ip link add cveth type veth peer name endp
host Q ip link set endp netns cap4E
host Q ip link set cveth master br-c
host Q ip link set cveth up
host E ip link set endp up
host E ip addr add 10.77.0.1/24 dev endp
host Q ip addr add 10.77.0.3/24 dev br-l
host E /root/wmesh-measure-endpoint -listen 10.77.0.1:8191 -path /probe.bin -bytes 1048576 >"$stage/endpoint.log" 2>&1 </dev/null &
host P iw phy "$p_up" interface add uplink type managed
host Q iw phy "$q_leaf" interface add leafradio type managed
ap C "$q_up" wmbh0 br-c g 1
ap A "$p_front" wmbh0 br-a a 149
ap B "$p_front" wmbh1 br-b a 149
root_bss=$(rolecmd C cat /sys/class/net/wmbh0/address)
a_bss=$(rolecmd A cat /sys/class/net/wmbh0/address)
b_bss=$(rolecmd B cat /sys/class/net/wmbh1/address)
agent_ A "$AID" 6a uplink causta br-a "$root_bss" 2412
agent_ B "$BID" 6b uplink cubsta br-b "$root_bss" 2412
a_sta=$(rolecmd A cat /sys/class/net/causta/address)
b_sta=$(rolecmd B cat /sys/class/net/cubsta/address)
[ "$a_sta" != "$b_sta" ]
waitcmd 40 authorized C "$q_up" wmbh0 "$a_sta"; authorized C "$q_up" wmbh0 "$a_sta"
waitcmd 40 authorized C "$q_up" wmbh0 "$b_sta"; authorized C "$q_up" wmbh0 "$b_sta"
agent_ L "$LID" 6c leafradio cleafsta br-l "$a_bss" 5745 -parent-trial-experimental \
	-parent-trial-discovered-target-experimental -parent-trial-source-ip 10.77.0.3 -parent-trial-root-ip 10.77.0.1 \
	-parent-trial-measure-experimental -parent-trial-measure-ip 10.77.0.1 -parent-trial-measure-port 8191 \
	-parent-trial-measure-path /probe.bin -parent-trial-measure-bytes 1048576 -parent-trial-service-budget-ms 5
leaf_mac=$(rolecmd L cat /sys/class/net/cleafsta/address)
waitcmd 40 authorized A "$p_front" wmbh0 "$leaf_mac"; authorized A "$p_front" wmbh0 "$leaf_mac"
rolecmd L ip route get 10.77.0.1 from 10.77.0.3 | grep 'dev br-l'
waitcmd 30 rolecmd L ping -I 10.77.0.3 -c1 -W1 10.77.0.1
boot=$(cat /proc/sys/kernel/random/boot_id)
printf '{"boot_id":"%s","stations":[{"node_id":"%s","station_mac":"%s"}]}\n' "$boot" "$LID" "$leaf_mac" >"$stage/C/stations"
for r in A B L; do case "$r" in A) id=$AID;; B) id=$BID;; L) id=$LID;; esac
	printf '%s 1 %s\n' "$id" "$(cat "$stage/$r/control.key")"
done >"$stage/C/agents"
rolecmd C env WMESH_AP_MODE=root "$elf" controller -net "$net" -id "$CID" -agents "$stage/C/agents" \
	-status "$stage/C/status" -control-interface br-c -protocol-v3-experimental -auto-parent-experimental \
	-auto-parent-degraded-explore-experimental -remote-parent-proof-experimental -parent-stations-file "$stage/C/stations" \
	>"$stage/C/daemon.log" 2>&1 </dev/null &
waitcmd 100 rolecmd C sh -ec 'test "$(jsonfilter -i "$1" -e @.active_nodes)" = 3 && test "$(jsonfilter -i "$1" -e @.backhaul_links)" = 3' sh "$stage/C/status"
cp "$stage/C/status" "$stage/C/before.json"
# Bridge MACs are assigned above. Prove the endpoint really forwards through
# distinct WDS children at C and verify the leaf moved between those ports.
port_for(){
	rolecmd C bridge fdb show br br-c | awk -v mac="$1" '$1==mac && /master br-c/ {print $3}'
}
rolecmd C bridge fdb show br br-c >"$stage/fdb-before"
a_port=$(port_for 02:ca:77:00:00:0a)
b_port=$(port_for 02:ca:77:00:00:0b)
for p in "$a_port" "$b_port"; do case "$p" in wmbh0.sta[0-9]*) ;; *) echo "unverified root WDS child: $p"; exit 1;; esac; done
[ "$a_port" != "$b_port" ]
[ "$(port_for 02:ca:77:00:00:0d)" = "$a_port" ]
echo "root authorized A=$a_sta dev=$a_port B=$b_sta dev=$b_port leaf_before=$a_port"
# A's wireless egress to L, not the common fronthaul PHY. Only the dedicated
# incumbent WDS child sees delay; the sibling's WDS egress is disjoint.
port=$(rolecmd A bridge fdb show br br-a | awk '$1=="02:ca:77:00:00:0d" && /master br-a/ {print $3}')
case "$port" in wmbh0.sta[0-9]*) ;; *) echo "unverified A egress: $port"; exit 1;; esac
rolecmd A tc qdisc add dev "$port" root handle 1: htb default 10
for band in 10 20; do rolecmd A tc class add dev "$port" parent 1: classid "1:$band" htb rate 1gbit quantum 1514; done
rolecmd A tc qdisc add dev "$port" parent 1:20 handle 30: netem delay 12ms
rolecmd A tc filter add dev "$port" protocol ip parent 1: prio 1 u32 match ip protocol 6 0xff match ip sport 8191 0xffff match u8 0x12 0x12 at 33 flowid 1:20
rolecmd L tc qdisc add dev br-l root netem rate 16mbit
host E tc qdisc add dev endp root netem rate 16mbit
waitcmd 450 grep -E "parent-trial: reconciled .*node=$LID outcome=2" "$stage/C/daemon.log"
grep 'parent-trial:' "$stage/C/daemon.log"
grep 'parent-service:' "$stage/L/daemon.log"
rolecmd L iw dev cleafsta link | grep -Fi "Connected to $b_bss"
authorized B "$p_front" wmbh1 "$leaf_mac"
rolecmd L ping -I 10.77.0.3 -c5 -i .1 -W1 10.77.0.1 | grep ' 0% packet loss'
rolecmd C bridge fdb show br br-c >"$stage/fdb-after"
[ "$(port_for 02:ca:77:00:00:0d)" = "$b_port" ]
echo "root leaf_after=$b_port"
waitcmd 50 rolecmd C sh -ec 'test "$(jsonfilter -i "$1" -e @.backhaul_links)" = 3 && jsonfilter -i "$1" -e "@.nodes[@.id=\"$2\"].links[*].peer_mac" | grep -Fx "$3"' sh "$stage/C/status" "$LID" "$(echo "$b_bss" | tr -d :)"
cp "$stage/C/status" "$stage/C/after.json"

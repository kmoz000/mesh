#!/bin/sh
# Runs inside the lab VM (OpenWrt). Builds a three-node Wi-Fi mesh out of
# mac80211_hwsim radios: every node is a container (its own network, mount and
# UTS namespaces on an overlay of the OpenWrt root) holding two simulated
# 6 GHz radios, a "low" one and a "high" one.
#
#   C  controller   low radio: backhaul AP              high radio: idle
#   A  agent        low radio: backhaul STA -> C        high radio: backhaul AP
#   B  agent        low radio: idle                     high radio: backhaul STA -> A
#
# The station links are created and kept by wmeshd itself; the APs are plain
# hostapd. Nothing but the radios joins the nodes, so every control datagram
# and every ping crosses simulated Wi-Fi.
set -u
LAB=/lab
SSID=wmesh-bh
LOW_CH=37;   LOW_FREQ=6135;  LOW_CENTER=39    # UNII-5, 80 MHz
HIGH_CH=149; HIGH_FREQ=6695; HIGH_CENTER=151  # UNII-7, 80 MHz
NET=574d534801020304
CID=c0000000000000000000000000000001
AID=a0000000000000000000000000000002
BID=b0000000000000000000000000000003
KEY_A=$(printf '6a%.0s' $(seq 32)); KEY_B=$(printf '6b%.0s' $(seq 32))
NETKEY=$(printf '5c%.0s' $(seq 32))
STALE_TTL=${STALE_TTL:-6}

pid() { cat $LAB/$1/pid; }
# in_ NODE CMD...: run a command inside a node's container
in_() { n=$1; shift; nsenter -t "$(pid $n)" -n -m -u chroot $LAB/$n/root "$@"; }
now() { awk '{print $1}' /proc/uptime; }

radios() {
	rmmod mac80211_hwsim 2>/dev/null
	insmod mac80211_hwsim radios=6 || exit 1
	iw reg set CA      # a domain whose 6 GHz band allows AP operation end to end
	sleep 1
	ls /sys/class/ieee80211 | sort -V > $LAB/phys
}

node() { # node NAME LOWPHY HIGHPHY
	n=$1; mkdir -p $LAB/$n/upper $LAB/$n/work $LAB/$n/root
	unshare -n -m -u sh -c "echo \$\$ > $LAB/$n/pid; exec sleep 100000000" </dev/null >/dev/null 2>&1 &
	while [ ! -s $LAB/$n/pid ]; do sleep 0.1; done
	nsenter -t "$(pid $n)" -n -m -u sh -c "
		mount -t overlay overlay -o lowerdir=/,upperdir=$LAB/$n/upper,workdir=$LAB/$n/work $LAB/$n/root &&
		mount -t proc proc $LAB/$n/root/proc && mount -t sysfs sysfs $LAB/$n/root/sys &&
		mount -t tmpfs tmpfs $LAB/$n/root/tmp && mount -o bind /dev $LAB/$n/root/dev" || exit 1
	iw phy $2 set netns "$(pid $n)"; iw phy $3 set netns "$(pid $n)"
	in_ $n sh -c "
		echo wm-$n > /proc/sys/kernel/hostname
		mkdir -p /tmp/run /tmp/lock /etc/wmeshd; ip link set lo up
		iw phy $2 interface add wl-low type managed; iw phy $3 interface add wl-high type managed
		ip link add br-mesh type bridge; ip link set br-mesh up
		echo $NETKEY > /etc/wmeshd/net.key; chmod 600 /etc/wmeshd/net.key"
}

ap() { # ap NODE PHY IFNAME CHANNEL CENTER
	in_ $1 sh -c "
	[ -d /sys/class/net/$3 ] || iw phy $2 interface add $3 type __ap
	cat > /tmp/hostapd-$3.conf <<X
interface=$3
bridge=br-mesh
driver=nl80211
ctrl_interface=/var/run/hostapd
ssid=$SSID
country_code=CA
hw_mode=a
channel=$4
op_class=133
ieee80211ax=1
he_oper_chwidth=1
he_oper_centr_freq_seg0_idx=$5
wpa=2
wpa_key_mgmt=SAE
rsn_pairwise=CCMP
ieee80211w=2
sae_pwe=1
sae_password=\$(cat /root/bhpsk)
wds_sta=1
wds_bridge=br-mesh
X
	hostapd -B -P /tmp/run/hostapd-$3.pid /tmp/hostapd-$3.conf > /tmp/hostapd-$3.log 2>&1"
}

supplicant() { in_ $1 sh -c "wpa_supplicant -B -g /var/run/wpa_supplicantglobal -P /tmp/run/wpa.pid > /tmp/wpa.log 2>&1"; }

# Keep the daemon's station interface in the node's bridge, as a hotplug rule
# would on a router: react to link events instead of polling.
bridge_sta() {
	in_ $1 sh -c "(ip monitor link | while read l; do case \"\$l\" in *wmbhsta0*) [ -d /sys/class/net/wmbhsta0/brport ] || ip link set wmbhsta0 master br-mesh 2>/dev/null;; esac; done) </dev/null >/dev/null 2>&1 &"
}

controller() {
	in_ C sh -c "umask 077; printf '%s\n' '$AID 1 $KEY_A' '$BID 1 $KEY_B' > /etc/wmeshd/agents.txt
	WMESH_AP_MODE=root /root/wmeshd controller -net $NET -id $CID -agents /etc/wmeshd/agents.txt -state /tmp/state -stale-ttl $STALE_TTL </dev/null >> /tmp/wmeshd.log 2>&1 &
	echo \$! > /tmp/run/wmeshd.pid"
}

agent() { # agent NODE
	case $1 in A) id=$AID; key=$KEY_A; dev=wl-low; freq=$LOW_FREQ;; B) id=$BID; key=$KEY_B; dev=wl-high; freq=$HIGH_FREQ;; esac
	in_ $1 sh -c "umask 077; echo $key > /etc/wmeshd/control.key
	WMESH_AP_MODE=relay WMESH_BACKHAUL_SSID=$SSID WMESH_BACKHAUL_RADIO=$dev WMESH_BACKHAUL_STA_IF=wmbhsta0 \
	WMESH_BACKHAUL_4ADDR=1 WMESH_BACKHAUL_FREQ=$freq WMESH_BACKHAUL_KEY_FILE=/etc/wmeshd/net.key \
	/root/wmeshd agent -net $NET -id $id -controller-id $CID -key-file /etc/wmeshd/control.key -key-id 1 </dev/null >> /tmp/wmeshd.log 2>&1 &
	echo \$! > /tmp/run/wmeshd.pid"
}

up() {
	down; mkdir -p $LAB; mount | grep -q " $LAB " || mount -t tmpfs -o size=64m tmpfs $LAB
	radios
	set -- $(cat $LAB/phys)
	node C $1 $2; node A $3 $4; node B $5 $6
	echo "$1 $2 $3 $4 $5 $6" > $LAB/assign
	in_ C ip addr add 10.77.0.1/24 dev br-mesh; in_ A ip addr add 10.77.0.2/24 dev br-mesh; in_ B ip addr add 10.77.0.3/24 dev br-mesh
	ap C $1 wmbh0 $LOW_CH $LOW_CENTER
	ap A $4 wmbh1 $HIGH_CH $HIGH_CENTER
	supplicant A; supplicant B; bridge_sta A; bridge_sta B
	controller
	[ "${1:-}" = "" ] || true
}

down() {
	if [ -f /tmp/ca-parent-medium.pid ]; then
		medium_pid=$(cat /tmp/ca-parent-medium.pid)
		case "$medium_pid" in
			""|*[!0-9]*) ;;
			*) if [ "$(readlink "/proc/$medium_pid/exe")" = /tmp/ca-wmediumd-rf ]; then
				kill "$medium_pid" 2>/dev/null || true
			fi ;;
		esac
		rm -f /tmp/ca-parent-medium.pid
	fi
	for n in C A B; do
		[ -s $LAB/$n/pid ] || continue
		ns=$(readlink /proc/$(pid $n)/ns/net 2>/dev/null) || continue
		for q in /proc/[0-9]*/ns/net; do
			[ "$(readlink $q 2>/dev/null)" = "$ns" ] && kill -9 "$(echo $q | cut -d/ -f3)" 2>/dev/null
		done
	done
	sleep 0.5; rmmod mac80211_hwsim 2>/dev/null
	mount | grep -q " $LAB " && umount -l $LAB 2>/dev/null
	return 0
}

# ---- conditions and probes used by the test driver --------------------------
view()   { in_ C cat /tmp/state 2>/dev/null; }
fresh()  { v=$(view); for i in "$@"; do echo "$v" | grep -q "^node $i .* stale=false age=" || return 1; done; }
stale()  { v=$(view); for i in "$@"; do echo "$v" | grep -q "^node $i .* stale=true age=" || return 1; done; }
bhlink() { view | awk -v id="$1" '$1=="node"{on=($2==id)} on&&$1=="link"&&/flags=0x0[4-7]/{f=1} END{exit !f}'; }  # backhaul link in the view
linked() { in_ $1 iw dev wmbhsta0 link 2>/dev/null | grep -q '^Connected'; }
unlinked() { ! linked $1; }
reach()  { in_ $1 ping -c 1 -W 1 -q $2 >/dev/null 2>&1; }
newboot(){ ! view | grep -q "^node $1 boot=$2 "; }

# wait SECONDS CONDITION...: print how long the condition took to hold
wait_() {
	t=$1; shift; t0=$(now)
	while :; do
		if "$@"; then awk -v a=$t0 -v b=$(now) 'BEGIN{printf "%.2f\n", b-a}'; return 0; fi
		awk -v a=$t0 -v b=$(now) -v t=$t 'BEGIN{exit !(b-a>t)}' && { echo timeout; return 1; }
		sleep 0.05
	done
}

# outage NODE IP SECONDS: ping every 50 ms and report "sent lost longest-gap-ms"
outage() {
	in_ $1 /usr/bin/ping -i 0.05 -w $3 -W 1 -O $2 2>/dev/null | awk '
		/^no answer yet/ {lost++; run++; if (run>max) max=run; next}
		/bytes from/ {run=0}
		/packets transmitted/ {sent=$1}
		END {printf "%d %d %d\n", sent, lost, max*50}'
}

stop_proc() { in_ $1 sh -c "kill -9 \$(cat /tmp/run/$2.pid) 2>/dev/null; rm -f /tmp/run/$2.pid"; }

case "${1:-}" in
	agent-wired|agent-wired-bounded|agent-control-ingress) . /root/parent-switch.sh; . /root/agent-wired.sh; agent_wired "$1" ;;
	client-roam) shift; exec sh /root/client-roam.sh "$@" ;;
	parent-unpinned) . /root/parent-switch.sh; parent_unpinned ;;
	parent-unpinned-fault) . /root/parent-switch.sh; parent_unpinned fault ;;
	parent-unpinned-strong-fault) . /root/parent-switch.sh; parent_unpinned strong-fault ;;
	parent-proof-return) . /root/parent-switch.sh; parent_proof_return ;;
	parent-service-budget-negative|parent-service-budget-positive|parent-handshake-negative|parent-handshake-gain|parent-cold-rc5|parent-cold-next|parent-switch|parent-partial-revocation|parent-rollback|parent-service-gain|parent-service-rotation|parent-service-loss|parent-degraded-relay|parent-proof-recovery) . /root/parent-switch.sh; parent_switch "$1" ;;
	up|down|view) "$1" ;;
	in) shift; in_ "$@" ;;
	wait) shift; wait_ "$@" ;;
	ap|agent|controller|supplicant|bridge_sta|outage|stop_proc|fresh|stale|linked|unlinked|reach|bhlink|newboot) "$@" ;;
	*) echo "usage: lab.sh up|down|view|in NODE CMD...|wait SECS COND...|agent NODE|..." >&2; exit 2 ;;
esac

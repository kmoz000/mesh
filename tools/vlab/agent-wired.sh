# Sourced by lab.sh inside a disposable OpenWrt VM.
# C is the upstream bridge/AP, A the production relay, B a downstream client.

agent_wired_master() {
	in_ A sh -c 'm=$(readlink "/sys/class/net/$1/master" 2>/dev/null || :); [ "${m##*/}" = "$2" ]' sh "$1" "$2"
}
agent_wired_exclusive() {
	agent_wired_master "$1" br-mesh && agent_wired_master "$2" ""
}
agent_wired_evidence() {
	phase=$1 port=$2 other=$3
	agent_wired_exclusive "$port" "$other" || return 1
	in_ B /usr/bin/ping -n -c 3 -W 1 -I 198.18.25.3 198.18.25.1 |
		grep -q '3 packets transmitted, 3 received' || return 1
	if [ "$phase" != stopped ]; then
		wait_ 5 in_ A sh -ec '[ "$(jsonfilter -i /tmp/status.json -e @.uplink.selected)" = "$1" ]' sh "$port" >/dev/null || return 1
	fi
	client=$(in_ B cat /sys/class/net/test-client/address)
	fdb=$(in_ C bridge fdb show br br-mesh | awk -v mac="$client" '$1==mac && /master br-mesh/ {print $3}')
	case "$port:$fdb" in a-wire:c-wire|wmbhsta0:wmbh0.sta[0-9]*) ;; *) echo "unexpected root FDB for $client: $fdb" >&2; return 1;; esac
	echo "phase=$phase active=$port other_master=none upstream_fdb=$fdb client_replies=3/3"
}
agent_wired_capture() {
	in_ B sh -ec 'tcpdump -p -U -n -i "$1" -w "/tmp/$1.pcap" "ether proto 0x88b5 or icmp" </dev/null >"/tmp/$1.capture" 2>&1 & echo $! >"/tmp/$1.pid"' sh "$1" || return 1
	wait_ 3 in_ B grep -q 'listening on' "/tmp/$1.capture" >/dev/null
}
agent_wired_count() {
	in_ B sh -ec 'tcpdump -q -n -r "/tmp/$1.pcap" "$2" 2>/dev/null | wc -l' sh "$1" "$2" | tr -d ' '
}
agent_wired_vendor() {
	in_ C sh -ec 'rm -f /tmp/spare-beacon; tcpdump -U -p -n -s0 -c 1 -i wl-high -w /tmp/spare-beacon "type mgt subtype beacon and wlan addr2 $1" </dev/null >/tmp/beacon.log 2>&1 & echo $! >/tmp/beacon.pid' sh "$1" || return 1
	wait_ 4 in_ C grep -q '1 packet captured' /tmp/beacon.log >/dev/null || return 1
	raw=$(in_ C hexdump -v -e '1/1 "%02x"' /tmp/spare-beacon) || return 1
	sentinel=absent; mesh=absent
	case "$raw" in *dd0400112233*) sentinel=present ;; esac
	case "$raw" in *dd1103574d01*) mesh=present ;; esac
	echo "sentinel_$sentinel,mesh_$mesh"
}
agent_wired_timed() {
	secs=$(wait_ "$2" agent_wired_exclusive "$3" "$4") || return 1
	echo "$1=$secs"
}
agent_wired() {
	echo "binary_sha256=$(sha256sum /root/cameshd | cut -d' ' -f1)"
	control_flags=
	ingress_only=0
	if [ "${1:-}" = agent-control-ingress ]; then ingress_only=1; fi
	if [ "${1:-}" = agent-wired-bounded ] || [ "$ingress_only" = 1 ]; then control_flags='-control-interface br-mesh -manage-aps=false'; fi
	down
	mkdir -p "$LAB"; mount -t tmpfs -o size=96m tmpfs "$LAB" || return 1
	radios; set -- $(cat "$LAB/phys")
	node C "$1" "$2"; node A "$3" "$4"; node B "$5" "$6"
	# No bridge_sta helper. Only the production relay manager may add or
	# remove either of its upstream bridge ports after the daemon starts.
	ip link add c-wire type veth peer name a-wire || return 1
	ip link set c-wire netns "$(pid C)" && ip link set a-wire netns "$(pid A)" || return 1
	ip link add a-client type veth peer name test-client || return 1
	ip link set a-client netns "$(pid A)" && ip link set test-client netns "$(pid B)" || return 1
	in_ C sh -ec 'ip link set br-mesh address 02:00:00:23:00:01; ip addr add 198.18.25.1/24 dev br-mesh; ip link set c-wire master br-mesh; ip link set c-wire up' || return 1
	in_ A sh -ec 'ip link set br-mesh address 02:00:00:23:00:02; ip addr add 198.18.25.2/24 dev br-mesh; ip link set a-client master br-mesh; ip link set a-client up; ip link set a-wire up' || return 1
	in_ B sh -ec 'ip addr add 198.18.25.3/24 dev test-client; ip link set test-client up' || return 1
	ip link add a-outside type veth peer name b-outside || return 1
	ip link set a-outside netns "$(pid A)" && ip link set b-outside netns "$(pid B)" || return 1
	in_ A sh -ec 'ip addr add 198.18.26.1/30 dev a-outside; ip link set a-outside up' || return 1
	in_ B sh -ec 'ip addr add 198.18.26.2/30 dev b-outside; ip link set b-outside up' || return 1
	agent_wired_capture b-outside && agent_wired_capture test-client || return 1
	in_ A /usr/bin/ping -n -I a-outside -c 1 198.18.26.2 >/dev/null || return 1
	# Independent test AP on A's otherwise unused PHY. Capture the actual
	# transmitted beacon IE from C; config-file comparison misses runtime SETs.
	in_ A iw phy "$4" interface add spareap type __ap || return 1
	in_ A sh -ec "cat >/tmp/spare.conf <<AP
interface=spareap
driver=nl80211
ctrl_interface=/var/run/hostapd-$4
ssid=fixture-spare
hw_mode=g
channel=11
vendor_elements=dd0400112233
AP
	hostapd -B /tmp/spare.conf >/tmp/spare.log 2>&1" || return 1
	spare=$(in_ A cat /sys/class/net/spareap/address)
	in_ C sh -ec 'iw dev wl-high set type monitor; ip link set wl-high up; iw dev wl-high set freq 2462' || return 1
	wait_ 5 in_ A sh -c "hostapd_cli -p /var/run/hostapd-$4 -i spareap status | grep -q state=ENABLED" >/dev/null || return 1
	ie_before=$(agent_wired_vendor "$spare")
	echo "vendor_ie_before=$ie_before"
	[ "$ie_before" = "sentinel_present,mesh_absent" ] || return 1
	parent_ap C "$1" wmbh0 || return 1
	bss=$(in_ C cat /sys/class/net/wmbh0/address)
	supplicant A || return 1
	# The station represents a provisioner-owned standby. Launch the actual
	# agent afterwards so adoption goes through its normal global STATUS path.
	in_ A /root/cameshd backhaul form -radio wl-low -if wmbhsta0 -4addr -ssid "$SSID" -bssid "$bss" -freq 2412 -key-file /root/bhpsk || return 1
	sta=$(in_ A cat /sys/class/net/wmbhsta0/address)
	peer_flags=$(in_ C hostapd_cli -p "/var/run/hostapd-$1" -i wmbh0 sta "$sta" | sed -n 's/^flags=//p')
	case "$peer_flags" in *'[AUTHORIZED]'*'[MFP]'*) ;; *) return 1 ;; esac
	case "$peer_flags" in *'[WDS]'*) ;; *) return 1 ;; esac
	echo "upstream_sta_flags=$peer_flags"
	in_ A iw dev wmbhsta0 info | grep -q '4addr: on' || return 1
	in_ A sh -ec "umask 077; echo '$KEY_A' > /etc/wmeshd/control.key
		WMESH_AP_MODE=relay WMESH_BACKHAUL_SSID='$SSID' WMESH_BACKHAUL_RADIO=wl-low WMESH_BACKHAUL_STA_IF=wmbhsta0 \
		WMESH_BACKHAUL_4ADDR=1 WMESH_BACKHAUL_BSSID='$bss' WMESH_BACKHAUL_FREQ=2412 \
		WMESH_UPLINK_FAILOVER=1 WMESH_UPLINK_BRIDGE=br-mesh WMESH_UPLINK_WIRED_IF=a-wire WMESH_UPLINK_HEALTH_TARGET=198.18.25.1 \
		/root/cameshd agent -net '$NET' -id '$AID' -controller-id '$CID' -key-id 1 -key-file /etc/wmeshd/control.key \
		-status /tmp/status.json $control_flags </dev/null >/tmp/wmeshd.log 2>&1 &
		echo \$! >/tmp/run/wmeshd.pid" || return 1
	wait_ 12 in_ A grep -q 'agent backhaul observed: wmbhsta0' /tmp/wmeshd.log >/dev/null || return 1
	echo "agent_standby=adopted phy=$3 bssid=$bss station=$sta fouraddr=on"
	wait_ 8 agent_wired_exclusive a-wire wmbhsta0 >/dev/null || return 1
	agent_wired_evidence baseline a-wire wmbhsta0 || return 1
	if [ "$ingress_only" = 1 ]; then agent_control_ingress; return $?; fi
	in_ B sh -ec '/usr/bin/ping -n -D -i 0.05 -I 198.18.25.3 198.18.25.1 > /tmp/client-stream 2>&1 & echo $! > /tmp/stream.pid' || return 1
	wait_ 2 in_ B grep -q 'bytes from' /tmp/client-stream >/dev/null || return 1
	in_ C ip link set c-wire down || return 1
	agent_wired_timed carrier_down_to_membership_s 6 wmbhsta0 a-wire || return 1
	agent_wired_evidence carrier_down wmbhsta0 a-wire || return 1
	in_ C ip link set c-wire up || return 1
	agent_wired_timed carrier_return_to_membership_s 8 a-wire wmbhsta0 || return 1
	agent_wired_evidence carrier_return a-wire wmbhsta0 || return 1

	in_ C nft add table netdev wired_gate && in_ C nft 'add chain netdev wired_gate upstream { type filter hook ingress device c-wire priority -100; }' && in_ C nft 'add rule netdev wired_gate upstream drop' || return 1
	[ "$(in_ A cat /sys/class/net/a-wire/carrier)" = 1 ] || return 1
	agent_wired_timed carrier_up_blackhole_to_membership_s 8 wmbhsta0 a-wire || return 1
	agent_wired_evidence carrier_up_blackhole wmbhsta0 a-wire || return 1
	in_ C nft delete table netdev wired_gate || return 1
	agent_wired_timed health_return_to_membership_s 8 a-wire wmbhsta0 || return 1
	agent_wired_evidence health_return a-wire wmbhsta0 || return 1
	in_ B sh -ec 'kill -INT "$(cat /tmp/stream.pid)"; sleep 0.2; grep "packets transmitted" /tmp/client-stream' || return 1
	in_ B cat /tmp/client-stream | awk '/^\[/ && /bytes from/ { t=$1; gsub(/[][]/,"",t); if (seen && t-last>gap) gap=t-last; last=t; seen++ } END { if (seen<2) exit 1; printf "longest_reply_gap_s=%.3f\n",gap }' || return 1
	ie_during=$(agent_wired_vendor "$spare")
	echo "vendor_ie_during=$ie_during"
	for dev in b-outside test-client; do
		in_ B sh -ec 'kill -INT "$(cat /tmp/$1.pid)"' sh "$dev" || return 1
	done
	sleep 0.3
	outside=$(agent_wired_count b-outside 'ether proto 0x88b5')
	inside=$(agent_wired_count test-client 'ether proto 0x88b5')
	positive=$(agent_wired_count b-outside icmp)
	echo "mesh_control_inside=$inside mesh_control_outside=$outside outside_icmp=$positive"
	[ "$positive" -ge 2 ] && [ "$inside" -gt 0 ] || return 1
	if [ -n "$control_flags" ]; then
		[ "$outside" = 0 ] && [ "$ie_during" = "$ie_before" ] || return 1
	else
		[ "$outside" -gt 0 ] && [ "$ie_during" = "sentinel_absent,mesh_present" ] || return 1
	fi
	in_ A grep 'agent uplink: bridge' /tmp/wmeshd.log || return 1
	in_ A sh -ec 'kill -TERM "$(cat /tmp/run/wmeshd.pid)"' || return 1
	wait_ 4 in_ A sh -c '! kill -0 "$(cat /tmp/run/wmeshd.pid)" 2>/dev/null' >/dev/null || return 1
	agent_wired_evidence stopped a-wire wmbhsta0 || return 1
	in_ A iw dev wmbhsta0 link | grep -q "^Connected to $bss" || return 1
	echo "agent_exit=observed standby_still_associated=yes"
}

agent_control_ingress() {
	# Capture at the recipient, independent of agent status and the sender.
	for dev in a-outside br-mesh; do
		in_ A sh -ec 'tcpdump -n -q -l -p -i "$1" "ether proto 0x893a or (ether proto 0x88b5 and ether[19] = 2)" >"/tmp/ingress-$1.log" 2>&1 </dev/null & echo $! >"/tmp/ingress-$1.pid"' sh "$dev" || return 1
		wait_ 3 in_ A grep -q 'listening on' "/tmp/ingress-$dev.log" >/dev/null || return 1
	done
	for dev in b-outside test-client; do
		case "$dev" in b-outside) dst=a-outside ;; test-client) dst=br-mesh ;; esac
		peer_al=$(in_ B cat /sys/class/net/"$dev"/address | tr -d :)
		dst_mac=$(in_ A cat /sys/class/net/"$dst"/address)
		in_ B /root/control-peer "$dev" "$dst_mac" || return 1
		wait_ 3 in_ A grep -qi 'IEEE1905.1' "/tmp/ingress-$dst.log" >/dev/null || return 1
		wait_ 3 in_ A grep -qi '0x88b5' "/tmp/ingress-$dst.log" >/dev/null || return 1
		sleep 2
		rx=$(in_ A jsonfilter -i /tmp/status.json -e @.metrics.rx_frames)
		queries=$(in_ A jsonfilter -i /tmp/status.json -e @.metrics.queries_recv)
		auth=$(in_ A jsonfilter -i /tmp/status.json -e @.metrics.auth_failures)
		decode=$(in_ A jsonfilter -i /tmp/status.json -e @.metrics.decode_errors)
		peers=$(in_ A jsonfilter -i /tmp/status.json -e '@.links[@.approximate=true].peer_mac')
		observed=no
		if echo "$peers" | grep -qx "$peer_al"; then observed=yes; fi
		echo "ingress=$dst received_capture=mesh_query,topology_discovery rx_frames=$rx queries_recv=$queries topology_peer=$observed auth_failures=$auth decode_errors=$decode"
		[ "$auth" = 0 ] && [ "$decode" = 0 ] && [ "$rx" = "$queries" ] || return 1
		if [ "$dst" = a-outside ]; then
			[ "$queries" = 0 ] && [ "$observed" = no ] || return 1
		else
			[ "$queries" = 1 ] && [ "$observed" = yes ] || return 1
		fi
	done
	in_ A sh -ec 'kill -TERM "$(cat /tmp/run/wmeshd.pid)"' || return 1
	wait_ 4 in_ A sh -c '! kill -0 "$(cat /tmp/run/wmeshd.pid)" 2>/dev/null' >/dev/null
}

# Sourced by lab.sh inside the disposable OpenWrt VM.
parent_ap() { # namespace, phy, interface
	n=$1 p=$2 vif=$3
	dir=/var/run/wmeshd-root-ap
	[ "$vif" = wmbh0 ] || dir=$dir-$vif
	in_ "$n" iw phy "$p" interface add "$vif" type __ap || return 1
	in_ "$n" sh -ec "
		umask 077
		mkdir -m 700 '$dir'
		echo '$p:$vif' > '$dir/owner'
		cat > '$dir/hostapd.conf' <<AP
interface=$vif
driver=nl80211
bridge=br-mesh
ctrl_interface=/var/run/hostapd-$p
ssid=$SSID
hw_mode=g
channel=1
wpa=2
wpa_key_mgmt=SAE
rsn_pairwise=CCMP
ieee80211w=2
sae_pwe=2
sae_password=\$(cat /root/bhpsk)
wds_sta=1
wds_bridge=br-mesh
AP
		hostapd -B '$dir/hostapd.conf' > /tmp/parent-ap.log 2>&1"
}

parent_agent() { # namespace, ID, pairwise key, radio, initial AP, extra CLI flags
	n=$1 id=$2 key=$3 dev=$4 first=$5; shift 5
	if [ "$n" = B ] && [ -n "${measure_ip:-}" ]; then
		if [ "${service_budget_case:-}" = positive ]; then
			set -- "$@" -parent-trial-service-budget-ms 5
		fi
		set -- "$@" -parent-trial-measure-experimental -parent-trial-measure-ip "$measure_ip" \
			-parent-trial-measure-port 8191 -parent-trial-measure-path /probe.bin -parent-trial-measure-bytes 1048576
	fi
	# Caller passes only fixture-owned arguments.
	in_ "$n" sh -c "umask 077; echo '$key' > /etc/wmeshd/control.key
		WMESH_PARENT_ACTION_JOURNAL=1 WMESH_AP_MODE=relay WMESH_BACKHAUL_SSID='$SSID' WMESH_BACKHAUL_RADIO='$dev' \
		WMESH_BACKHAUL_STA_IF=wmbhsta0 WMESH_BACKHAUL_4ADDR=1 WMESH_BACKHAUL_FREQ=2412 \
		WMESH_BACKHAUL_BSSID='$first' WMESH_BACKHAUL_KEY_FILE=/etc/wmeshd/net.key \
		/root/cameshd agent -net '$NET' -id '$id' -controller-id '$CID' -key-id 1 -key-file /etc/wmeshd/control.key \
		-protocol-v3-experimental -status /tmp/status.json \"\$@\" </dev/null > /tmp/wmeshd.log 2>&1 &
		echo \$! > /tmp/run/wmeshd.pid" sh "$@"
}

# Sample the *connected* STA's real counters while the source-bound ping
# is running. Noise is optional on hwsim, as in the production RF gate.
parent_budget_rf() (
	set -eu
	peer=$1
	old=$(in_ B iw dev wmbhsta0 station get "$peer")
	old_pkts=$(echo "$old" | awk '/tx packets:/ {print $3}')
	old_retries=$(echo "$old" | awk '/tx retries:/ {print $3}')
	sleep 1
	new=$(in_ B iw dev wmbhsta0 station get "$peer")
	pkts=$(echo "$new" | awk '/tx packets:/ {print $3}')
	retries=$(echo "$new" | awk '/tx retries:/ {print $3}')
	rssi=$(echo "$new" | awk '/^[[:space:]]*signal:/ {print $2}')
	noise=$(in_ B iw dev wmbhsta0 survey dump | awk '/frequency:/ {active=/in use/} active && /noise:/ {print $2}')
	test -n "$pkts" && test -n "$retries" && test -n "$old_pkts" && test -n "$old_retries" && test -n "$rssi"
	delta=$((pkts-old_pkts))
	test "$delta" -ge 8 && test "$retries" -ge "$old_retries"
	permil=$(((retries-old_retries)*1000/delta))
	test "$permil" -lt 160 && test "$rssi" -gt -75 && test "$rssi" -lt 0
	if [ -n "$noise" ]; then test "$noise" -lt 0 && test $((rssi-noise)) -ge 18; fi
	printf 'incumbent_rssi_dbm=%s survey_noise_dbm=%s tx_packets_delta=%s retry_permil=%s\n' "$rssi" "${noise:-unreported}" "$delta" "$permil"
)

parent_reconciled() {
	in_ C grep -Eq "parent-trial: reconciled id=[0-9]+ node=$BID( |$)" /tmp/wmeshd.log
}

parent_switch() {
	case_name=${1:-parent-switch}
	service_budget_case=
	case "$case_name" in
		parent-service-budget-positive|parent-service-budget-negative)
			service_budget_case=${case_name##*-}
			case_name=parent-handshake-gain ;;
	esac
	hide_readback=0
	if [ "$case_name" = parent-proof-recovery ]; then
		case_name=parent-degraded-relay
		hide_readback=1
	fi
	measure_ip=
	case "$case_name" in
		parent-service-gain|parent-service-rotation|parent-degraded-relay|parent-handshake-negative|parent-handshake-gain) measure_node=C; measure_ip=10.77.0.1 ;;
		parent-service-loss) measure_node=A; measure_ip=10.77.0.2 ;;
	esac
	down; mkdir -p "$LAB"; mount -t tmpfs -o size=96m tmpfs "$LAB" || return 1
	radios
	set -- $(cat "$LAB/phys")
	node C "$1" "$2"; node A "$3" "$4"; node B "$5" "$6"
	case "$case_name" in
		parent-handshake-*)
			for space in A B C; do
				in_ "$space" sh -c 'cat >/root/cameshd && chmod 700 /root/cameshd' < /tmp/ca-handshake-binary || return 1
			done ;;
	esac
	in_ C ip addr add 10.77.0.1/24 dev br-mesh
	in_ A ip addr add 10.77.0.2/24 dev br-mesh
	case "$case_name" in
		parent-cold-rc5|parent-cold-next)
			profile=${case_name##*-}
			for space in A B C; do in_ "$space" cp "/root/ca-cold-$profile" /root/cameshd || return 1; done ;;
		*) in_ B ip addr add 10.77.0.3/24 dev br-mesh ;;
	esac
	parent_ap C "$1" wmbh0 && parent_ap A "$4" wmbh1 || return 1
	root_bss=$(in_ C cat /sys/class/net/wmbh0/address)
	relay_bss=$(in_ A cat /sys/class/net/wmbh1/address)
	if [ "$case_name" = parent-service-rotation ]; then
		# A same-SSID, same-security AP on C's spare PHY is deliberately absent
		# from the root's station/parent ownership bindings. It must stay on air
		# during the decision, with greater measured signal than the real root.
		parent_ap C "$2" wmbh-rogue || return 1
		rogue_bss=$(in_ C cat /sys/class/net/wmbh-rogue/address)
		in_ C iw dev wmbh0 set txpower fixed 0 || return 1
		in_ A iw dev wmbh1 set txpower fixed 0 || return 1
	fi
	supplicant A; supplicant B; bridge_sta A; bridge_sta B
	parent_agent A "$AID" "$KEY_A" wl-low "$root_bss"
	initial_bss=$relay_bss target_bss=$root_bss
	if [ "$case_name" = parent-degraded-relay ] || [ "${case_name#parent-handshake-}" != "$case_name" ]; then
		initial_bss=$root_bss target_bss=$relay_bss
	fi
	case "$case_name" in
		parent-cold-*)
			printf '%s\n' "$KEY_B" | in_ B sh -c 'umask 077; cat >/etc/wmeshd/control.key' || return 1
			in_ B sh /root/ca-cold-relay-init.sh "$profile" "$NET" "$BID" "$CID" "$initial_bss" || return 1
			cold_pid=$(in_ B cat /tmp/run/wmeshd.pid)
			cold_start=$(awk '{print $22}' "/proc/$cold_pid/stat")
			wait_ 25 linked B || return 1
			if in_ B ip -4 route get 10.77.0.1 >/dev/null 2>&1; then return 1; fi
			printf 'station_associated_before_address parent=%s delay_seconds=8\n' "$(in_ B iw dev wmbhsta0 link | awk '/^Connected to/{print $3}')"
			sleep 8
			in_ B ip addr add 10.77.0.3/24 dev br-mesh || return 1
			in_ B ip route get 10.77.0.1
			printf 'address_added_after_association pid=%s start_ticks=%s\n' "$cold_pid" "$cold_start" ;;
		*)
			parent_agent B "$BID" "$KEY_B" wl-high "$initial_bss" -parent-trial-experimental \
				-parent-trial-discovered-target-experimental -parent-trial-source-ip 10.77.0.3 -parent-trial-root-ip 10.77.0.1 ;;
	esac
	wait_ 25 reach B 10.77.0.1 || return 1
	if [ "$case_name" = parent-service-rotation ]; then
		in_ B wpa_cli -i wmbhsta0 scan >/dev/null || return 1
		sleep 2
		in_ B wpa_cli -i wmbhsta0 scan_results > /tmp/rotation-scan || return 1
		awk -v rogue="$rogue_bss" -v root="$root_bss" '
			$1==rogue {r=$3; seenr=1} $1==root {v=$3; seenv=1}
			END {if (!seenr || !seenv || r<=v) exit 1;
				printf "unowned_bssid=%s signal=%s verified_root=%s signal=%s\n",rogue,r,root,v}' /tmp/rotation-scan || return 1
	fi
	start=$(in_ B iw dev wmbhsta0 link | awk '/^Connected to/{print $3}')
	[ "$start" = "$initial_bss" ] || return 1
	in_ B sh -ec '/usr/bin/ping -n -D -i 0.05 -I 10.77.0.3 -w 120 10.77.0.1 > /tmp/parent-pings 2>&1 &
		echo $! >/tmp/parent-ping.pid'
	wait_ 3 in_ B grep -q 'bytes from' /tmp/parent-pings || return 1
	root_ctrl=/var/run/hostapd-$1
	relay_ctrl=/var/run/hostapd-$4
	sta=$(in_ B cat /sys/class/net/wmbhsta0/address)
	expected_bss=$root_bss proof_node=C proof_sock=$root_ctrl proof_iface=wmbh0
	if [ "$case_name" = parent-rollback ]; then
		# Tag the established relay ingress before any trial. The root then
		# drops only leaf echo requests arriving through a different port.
		port=$(in_ C bridge fdb show br br-mesh | awk -v mac="$sta" '$1==mac && /master br-mesh/{print $3}')
		case "$port" in wmbh0.sta[0-9]*) ;; *) return 1 ;; esac
		in_ C nft add table netdev parent_path &&
			in_ C nft "add chain netdev parent_path input { type filter hook ingress device $port priority -100; }" &&
			in_ C nft 'add rule netdev parent_path input ip saddr 10.77.0.3 icmp type echo-request meta mark set 777 counter' &&
			in_ C nft add table inet parent_fault &&
			in_ C nft 'add chain inet parent_fault input { type filter hook input priority -100; }' &&
			in_ C nft 'add rule inet parent_fault input ip saddr 10.77.0.3 icmp type echo-request meta mark != 777 counter drop' || return 1
		reach B 10.77.0.1 &&
			in_ C nft list chain netdev parent_path input | grep -Eq 'counter packets [1-9][0-9]* bytes' &&
			in_ C nft list chain inet parent_fault input | grep -q 'counter packets 0 bytes' || return 1
		expected_bss=$relay_bss proof_node=A proof_sock=$relay_ctrl proof_iface=wmbh1
	fi
	explore_flag=
	if [ -n "$measure_ip" ]; then
		# Shape both directions of the relay-to-root hop. The leaf reaches a
		# root-hosted service more directly after switching, but a service
		# hosted on its old relay now crosses the impaired hop.
		port=$(in_ C bridge fdb show br br-mesh | awk -v mac="$sta" '$1==mac && /master br-mesh/{print $3}')
		case "$port" in wmbh0.sta[0-9]*) ;; *) return 1 ;; esac
		case "$case_name" in
			parent-handshake-*)
				# Both paths share the same bidirectional payload pacing. Only
				# SYN+ACK from the service on B's old direct WDS egress is delayed.
				for space in B C; do
					in_ "$space" tc qdisc add dev br-mesh root netem rate 16mbit || return 1
				done
				in_ C tc qdisc add dev "$port" root handle 1: htb default 10 || return 1
				for band in 10 20; do
					in_ C tc class add dev "$port" parent 1: classid "1:$band" htb rate 1gbit quantum 1514 || return 1
				done
				in_ C tc qdisc add dev "$port" parent 1:20 handle 30: netem delay 12ms || return 1
				in_ C tc filter add dev "$port" protocol ip parent 1: prio 1 u32 match ip protocol 6 0xff match ip sport 8191 0xffff match u8 0x12 0x12 at 33 flowid 1:20 || return 1
				capture_filter='tcp port 8191 and tcp[tcpflags] & tcp-syn != 0'
				# The enabled leaf also opens empty health-probe connections.
				# Keep bounded transfer headers to identify the four payload flows.
				[ "$service_budget_case" != positive ] || capture_filter='tcp port 8191'
				in_ B sh -c 'tcpdump --immediate-mode -s 120 -U -n -i br-mesh -w /tmp/handshakes.pcap "$1" >/tmp/capture.log 2>&1 </dev/null & echo $! >/tmp/capture.pid' sh "$capture_filter"
				wait_ 3 in_ B grep -q listening /tmp/capture.log || return 1 ;;
			*) in_ C tc qdisc add dev "$port" root netem delay 4ms rate 30mbit || return 1 ;;
		esac
		if [ "$case_name" = parent-degraded-relay ] || [ "${case_name#parent-handshake-}" != "$case_name" ]; then
			# In this case only the leaf's direct WDS port is rate limited.
			# The hwsim debugfs write interprets the unsigned input as s32.
			if [ -n "$service_budget_case" ]; then
				parent_budget_rf "$root_bss" || return 1
			else
				in_ C iw dev wmbh0 set txpower fixed 0 || return 1
				echo 4294967211 > "/sys/kernel/debug/ieee80211/$1/hwsim/rx_rssi" || return 1
				in_ B ping -c 1 -W 1 10.77.0.1 >/dev/null || return 1
				in_ B iw dev wmbhsta0 link | awk '/signal:/ {print "initial_signal_dbm=" $2; ok=($2 <= -75)} END {exit !ok}' || return 1
			fi
			expected_bss=$relay_bss proof_node=A proof_sock=$relay_ctrl proof_iface=wmbh1
			explore_flag=-auto-parent-degraded-explore-experimental
		else
			in_ A tc qdisc add dev wmbhsta0 root netem delay 4ms rate 30mbit || return 1
		fi
		in_ "$measure_node" sh -c "/root/wmesh-measure-endpoint -listen '$measure_ip:8191' -path /probe.bin -bytes 1048576 </dev/null >/tmp/service.log 2>&1 &"
		if [ "$case_name" = parent-handshake-negative ]; then
			expected_bss=$root_bss proof_node=C proof_sock=$root_ctrl proof_iface=wmbh0
		fi
		if [ "$case_name" = parent-service-loss ]; then
			expected_bss=$relay_bss proof_node=A proof_sock=$relay_ctrl proof_iface=wmbh1
		fi
	fi
	binding_args="-parent-stations-file /tmp/stations"
	if [ "$case_name" = parent-partial-revocation ]; then
		# The leaf is enrolled. A second, retired node still has an admin
		# mapping, but no key. Its presence must not disable the leaf's actor.
		in_ C chmod 700 /etc/wmeshd || return 1
		printf '{"schema":"wmesh.admin-stations.v1","root_id":"%s","network_id":"%s","stations":[{"node_id":"%s","station_mac":"%s"},{"node_id":"d0000000000000000000000000000004","station_mac":"02:aa:00:00:00:04"}]}\n' "$CID" "$NET" "$BID" "$sta" |
			in_ C sh -ec 'umask 077; cat > /etc/wmeshd/admin-stations.json' || return 1
		binding_args="-parent-admin-stations-file /etc/wmeshd/admin-stations.json"
	else
		boot=$(cat /proc/sys/kernel/random/boot_id)
		printf '{"boot_id":"%s","stations":[{"node_id":"%s","station_mac":"%s"}]}\n' "$boot" "$BID" "$sta" |
			in_ C sh -ec 'umask 077; cat >/tmp/stations' || return 1
	fi
	in_ C sh -ec "umask 077
		printf '%s\n' '$AID 1 $KEY_A' '$BID 1 $KEY_B' > /etc/wmeshd/agents.txt
		WMESH_AP_MODE=root /root/cameshd controller -net '$NET' -id '$CID' -agents /etc/wmeshd/agents.txt \
		-state /tmp/state -status /tmp/status.json -protocol-v3-experimental -auto-parent-experimental \
		$explore_flag -remote-parent-proof-experimental $binding_args </dev/null >/tmp/wmeshd.log 2>&1 &
		echo \$! >/tmp/run/wmeshd.pid"
	echo "initial_parent=$start target=$target_bss station=$sta"
	if [ "$hide_readback" = 1 ]; then
		# Hide only hostapd's control pathname in the disposable relay.
		# The AP keeps forwarding and the agent keeps exchanging Reports.
		wait_ 60 in_ A sh -c "hostapd_cli -p '$relay_ctrl' -i wmbh1 sta '$sta' | grep -q '\[AUTHORIZED\]'" || return 1
		in_ A mv "$relay_ctrl/wmbh1" "$relay_ctrl/.readback-held" || return 1
		sleep 18
		in_ A mv "$relay_ctrl/.readback-held" "$relay_ctrl/wmbh1" || return 1
		echo "relay_readback_unavailable_seconds=18"
	fi
	if [ "$case_name" = parent-cold-rc5 ]; then
		sleep 15
		test "$(awk '{print $22}' "/proc/$cold_pid/stat")" = "$cold_start" || return 1
		tr '\000' ' ' <"/proc/$cold_pid/cmdline" | grep -q -- '-parent-trial-' && return 1
		still=$(in_ B iw dev wmbhsta0 link | awk '/^Connected to/{print $3}')
		[ "$still" = "$initial_bss" ] && ! parent_reconciled && reach B 10.77.0.1 || return 1
		echo "negative_control same_process=$cold_pid parent=$still reachable=1 parent_worker_absent=1"
		return 0
	fi
	if [ "$service_budget_case" = negative ]; then
		# Wait for both authenticated reports, a viable cached alternate,
		# and source-bound service before starting the no-action period.
		for id in "$AID" "$BID"; do
			wait_ 25 in_ C sh -c "test -r /tmp/status.json && jsonfilter -i /tmp/status.json -e '@.nodes[*].id' | grep -Fxq '$id'" || return 1
		done
		wait_ 25 in_ B sh -c "wpa_cli -i wmbhsta0 scan_results | grep -Fiq '$relay_bss'" || return 1
		in_ B /root/source-tcp 10.77.0.3 10.77.0.1:8191 10.77.0.1 || return 1
		sleep 25
		parent_budget_rf "$root_bss" || return 1
		in_ C grep -q "parent-trial: queued" /tmp/wmeshd.log && return 1
		in_ B iw dev wmbhsta0 link | grep -Fqi "Connected to $root_bss" || return 1
		in_ C hostapd_cli -p "$root_ctrl" -i wmbh0 sta "$sta" | grep '^flags=' | grep -F '[MFP]' | grep -Fq '[AUTHORIZED]' || return 1
		in_ B /root/source-tcp 10.77.0.3 10.77.0.1:8191 10.77.0.1 || return 1
		sleep 1
		in_ B sh -c 'kill -INT "$(cat /tmp/capture.pid)"'; sleep .2
		in_ B tcpdump -tt -nn -r /tmp/handshakes.pcap 'tcp[tcpflags] & tcp-syn != 0' 2>/dev/null | awk '
			$7=="[S]," {start[$3]=$1}
			$7=="[S.]," {port=$5; sub(/:$/, "", port); if (!(port in start)) exit 1;
				ms=1000*($1-start[port]); print "disabled_control_connect_ms=" ms; if (ms<11) exit 1; n++}
			END {if(n<2)exit 1}' || return 1
		echo "service_budget_disabled no_proposal_or_switch=25s current_parent=$root_bss cached_alternate=$relay_bss"
		return 0
	fi
	wait_ 90 parent_reconciled || return 1
	if [ "$service_budget_case" = positive ]; then
		in_ C grep 'parent-trial: admission .*reason=slow_service ' /tmp/wmeshd.log || return 1
		in_ C grep "parent-trial: reconciled .* node=$BID outcome=2 " /tmp/wmeshd.log || return 1
		in_ A hostapd_cli -p "$relay_ctrl" -i wmbh1 sta "$sta" | grep '^flags=' | grep -F '[MFP]' | grep -F '[AUTHORIZED]' || return 1
	fi
	if [ "$case_name" = parent-service-rotation ]; then
		in_ C hostapd_cli -p "/var/run/hostapd-$2" -i wmbh-rogue status | grep -q '^state=ENABLED' || return 1
		in_ B wpa_cli -i wmbhsta0 scan_results | grep -qi "$rogue_bss" || return 1
		in_ C grep -q "parent-trial: reconciled id=1 node=$BID outcome=2 bssid=$(echo "$root_bss" | tr -d :)" /tmp/wmeshd.log || return 1
		echo "unowned_bssid_still_observed=$rogue_bss"
	fi
	if [ "$hide_readback" = 1 ]; then
		in_ C grep "parent-trial: rechecking id=.* node=$BID " /tmp/wmeshd.log || return 1
	fi
	final=$(in_ B iw dev wmbhsta0 link | awk '/^Connected to/{print $3}')
	if [ -n "$measure_ip" ]; then
		in_ B grep 'parent-service:' /tmp/wmeshd.log
		# Tie both complete measurements to the reconciled directive.
		trial_id=$(in_ C sed -n 's/.*parent-trial: reconciled id=\([0-9]*\) .*/\1/p' /tmp/wmeshd.log | tail -1)
		for stage in baseline candidate; do
			in_ B grep -Eq "parent-service: id=$trial_id stage=$stage .* upload_bps=[1-9][0-9]* download_bps=[1-9][0-9]* connect_us=[1-9][0-9]*( upload_connect_us=[1-9][0-9]*)?$" /tmp/wmeshd.log || return 1
		done
		in_ B awk -v id="id=$trial_id" -v mode="$case_name" '
			$1=="parent-service:" && $2==id {
				split($5,u,"="); split($6,d,"="); split($7,l,"="); split($8,h,"=")
				if ($3=="stage=baseline") {up=u[2]+0; down=d[2]+0; latency=l[2]+0; upload_latency=h[2]+0}
				if ($3=="stage=candidate") {u2=u[2]+0; d2=d[2]+0; l2=l[2]+0; h2=h[2]+0}
			}
			END {
				if (!up || !down || !latency || !u2 || !d2 || !l2) exit 1
				gain=(u2<d2?u2:d2)>1.10*(up<down?up:down)
				rates_ok=u2>=0.9*up && d2>=0.9*down
				latencies_ok=l2<=1.10*latency && (!upload_latency || !h2 || h2<=1.10*upload_latency)
				baseline_min=(latency<upload_latency?latency:upload_latency)
				target_max=(l2>h2?l2:h2)
				latency_gain=upload_latency>0 && h2>0 && target_max<0.90*baseline_min
				accept=rates_ok && ((gain && latencies_ok) || latency_gain)
				if (mode ~ /^parent-handshake-/ && (gain || !rates_ok || u2>1.10*up || d2>1.10*down)) exit 1
				if (mode=="parent-handshake-gain" && !latency_gain) exit 1
				if (mode !~ /^parent-handshake-/ && mode!="parent-service-loss" && !gain) exit 1
				exit accept!=(mode!="parent-service-loss" && mode!="parent-handshake-negative")
			}' /tmp/wmeshd.log || return 1
		outcome=2
		case "$case_name" in parent-service-loss|parent-handshake-negative) outcome=3 ;; esac
		in_ C grep -q "reconciled id=$trial_id node=$BID outcome=$outcome bssid=$(echo "$expected_bss" | tr -d :)" /tmp/wmeshd.log || return 1
	fi
	case "$case_name" in
		parent-handshake-*)
			in_ B sh -c 'kill -INT "$(cat /tmp/capture.pid)"'
			# Select the four connections that actually POST/GET the measured
			# payload, excluding empty budget probes to the same service.
			flows=
			if [ "$service_budget_case" = positive ]; then
				flows=$(in_ B tcpdump -nn -r /tmp/handshakes.pcap 'tcp dst port 8191 and (tcp[((tcp[12] & 0xf0) >> 2):4] = 0x47455420 or tcp[((tcp[12] & 0xf0) >> 2):4] = 0x504f5354)' 2>/dev/null | awk '{print $3}' | sort -u)
				test "$(echo "$flows" | wc -w)" -eq 4 || return 1
			fi
			in_ B tcpdump -tt -nn -r /tmp/handshakes.pcap 'tcp[tcpflags] & tcp-syn != 0' 2>/dev/null | awk -v flows="$flows" '
				BEGIN {split(flows,a); for (i in a) rpc[a[i]]=1}
				$7=="[S]," && (flows=="" || $3 in rpc) {start[$3]=$1}
				$7=="[S.]," {
					port=$5; sub(/:$/, "", port)
					if (flows!="" && !(port in rpc)) next
					if (!(port in start)) exit 1
					rtt[++n]=1000*($1-start[port]); delete start[port]
				}
				END {
					if (n!=4) exit 1
					printf "packet_capture_connect_ms baseline_upload=%.3f baseline_download=%.3f candidate_upload=%.3f candidate_download=%.3f\n",rtt[1],rtt[2],rtt[3],rtt[4]
					if (rtt[1]<11 || rtt[2]<11 || (rtt[3]>rtt[4]?rtt[3]:rtt[4])>=0.9*(rtt[1]<rtt[2]?rtt[1]:rtt[2])) exit 1
				}' || return 1 ;;
	esac
	if [ "$final" != "$expected_bss" ]; then
		echo "expected_parent=$expected_bss actual_parent=$final" >&2
		in_ C grep 'parent-trial:' /tmp/wmeshd.log >&2
		return 1
	fi
	if [ "$case_name" = parent-rollback ]; then
		in_ C nft list chain inet parent_fault input | grep -E 'counter packets [1-9][0-9]* bytes' || return 1
	fi
	in_ "$proof_node" hostapd_cli -p "$proof_sock" -i "$proof_iface" sta "$sta" | grep -q '^flags=.*\[AUTHORIZED\]' || return 1
	in_ B /usr/bin/ping -I 10.77.0.3 -c 5 -i 0.1 -W 1 10.77.0.1 | grep -q ' 0% packet loss' || return 1
	in_ B sh -c 'kill -INT "$(cat /tmp/parent-ping.pid)"'
	wait_ 3 in_ B grep -q 'packets transmitted' /tmp/parent-pings || return 1
	in_ B awk '/bytes from/ {
		t=$1; gsub(/[][]/, "", t); if (last && t-last>gap) gap=t-last; last=t; count++
	} /packets transmitted/ { sent=$1; received=$4 }
	END { if (sent<2 || received!=count) exit 1;
		printf "sent=%d received=%d max_reply_gap_ms=%.1f\n", sent, received, gap*1000 }' /tmp/parent-pings || return 1
	if [ "$case_name" = parent-cold-next ]; then
		test "$(awk '{print $22}' "/proc/$cold_pid/stat")" = "$cold_start" || return 1
		printf 'cold_shortcut same_process=%s start_ticks=%s\n' "$cold_pid" "$cold_start"
		in_ C grep 'parent-trial: reconciled' /tmp/wmeshd.log
	fi
	echo "reconciled_parent=$final authorized_on=$proof_node station=$sta"
}

# Reprice the two paths after the first transaction reconciles, in the same boot.
parent_proof_return() (
    set -eu
    phy_root=$(sed -n '1p' /lab/phys)
    phy_relay=$(sed -n '4p' /lab/phys)
    root_bss=$(in_ C cat /sys/class/net/wmbh0/address)
    relay_bss=$(in_ A cat /sys/class/net/wmbh1/address)
    sta=$(in_ B cat /sys/class/net/wmbhsta0/address)
    old=$(in_ B iw dev wmbhsta0 link | awk '/^Connected to/{print $3}')
    [ "$old" = "$relay_bss" ]
    # Re-enable the original root signal and degrade only the relay AP.
    echo 4294967256 > "/sys/kernel/debug/ieee80211/$phy_root/hwsim/rx_rssi"
    in_ C iw dev wmbh0 set txpower auto
    in_ A iw dev wmbh1 set txpower fixed 0
    echo 4294967211 > "/sys/kernel/debug/ieee80211/$phy_relay/hwsim/rx_rssi"
    in_ A tc qdisc replace dev wmbhsta0 root netem delay 4ms rate 30mbit
    relay_port=$(in_ C bridge fdb show br br-mesh | awk -v mac="$sta" '$1==mac && /master br-mesh/{print $3}')
    case "$relay_port" in wmbh0.sta[0-9]*) :;; *) exit 1;; esac
    in_ C tc qdisc replace dev "$relay_port" root netem delay 4ms rate 30mbit
    in_ B sh -c '/usr/bin/ping -n -D -i 0.05 -I 10.77.0.3 -w 85 10.77.0.1 >/tmp/return-pings 2>&1 & echo $! >/tmp/return-pid'
    wait_ 80 in_ C grep -Eq "parent-trial: reconciled id=2 node=b0000000000000000000000000000003 outcome=2 bssid=$(echo "$root_bss"|tr -d :)" /tmp/wmeshd.log
    in_ B iw dev wmbhsta0 link | grep -F "Connected to $root_bss"
    in_ C hostapd_cli -p "/var/run/hostapd-$phy_root" -i wmbh0 sta "$sta" | grep -F '[AUTHORIZED]'
    in_ B /usr/bin/ping -q -I 10.77.0.3 -c 5 -i 0.1 -W 1 10.77.0.1 | grep -F ' 0% packet loss'
    in_ B sh -c 'kill -INT "$(cat /tmp/return-pid)"'
    wait_ 3 in_ B grep -q 'packets transmitted' /tmp/return-pings
    in_ B awk '/bytes from/ {t=$1; gsub(/[][]/,"",t);if (last && t-last>gap) gap=t-last;last=t;count++} /packets transmitted/{sent=$1;received=$4} END{if(sent<2||received!=count)exit 1;printf "return_sent=%d return_received=%d return_max_gap_ms=%.1f\n",sent,received,gap*1000}' /tmp/return-pings
    in_ B grep 'parent-service: id=2 ' /tmp/wmeshd.log
)

# Disposable admission check: establish an unpinned leaf on its sole visible
# relay AP before the root's candidate AP exists, then introduce that AP.
parent_unpinned() {
    mode=${1:-normal}
    set -u
    echo STAGE_down; down || true; mkdir -p "$LAB"; mount -t tmpfs -o size=96m tmpfs "$LAB"
    echo STAGE_radios; radios
    set -- $(cat "$LAB/phys")
    node C "$1" "$2"; node A "$3" "$4"; node B "$5" "$6"
    in_ C ip addr add 10.77.0.1/24 dev br-mesh
    in_ A ip addr add 10.77.0.2/24 dev br-mesh
    in_ B ip addr add 10.77.0.3/24 dev br-mesh
    echo STAGE_relay_ap; parent_ap A "$4" wmbh1
    if [ "$mode" = strong-fault ]; then
        cat > /tmp/ca-parent-medium.cfg <<'CONFIG'
ifaces : {
 ids = ["42:00:00:00:00:00", "42:00:00:00:01:00", "42:00:00:00:02:00", "42:00:00:00:03:00", "42:00:00:00:04:00", "42:00:00:00:05:00"];
 links = ((0, 5, 35), (3, 5, 15));
};
CONFIG
        /tmp/ca-wmediumd-rf -c /tmp/ca-parent-medium.cfg -l 6 >/tmp/ca-parent-medium.log 2>&1 </dev/null &
        echo $! >/tmp/ca-parent-medium.pid
        sleep 1
        kill -0 "$(cat /tmp/ca-parent-medium.pid)" || return 1
        echo MEDIUM_MATRIX root_leaf_snr=35 relay_leaf_snr=15
    fi
    relay_bss=$(in_ A cat /sys/class/net/wmbh1/address)
    echo STAGE_leaf_supplicant; supplicant B; bridge_sta B
    parent_agent B "$BID" "$KEY_B" wl-high '' -parent-trial-experimental \
        -parent-trial-discovered-target-experimental -parent-trial-source-ip 10.77.0.3 -parent-trial-root-ip 10.77.0.1
    echo STAGE_leaf_wait; wait_ 25 linked B
    initial=$(in_ B iw dev wmbhsta0 link | awk '/^Connected to/{print $3}')
    [ "$initial" = "$relay_bss" ]
    in_ B /usr/bin/ping -I 10.77.0.3 -c 3 -W 1 10.77.0.2 >/dev/null
    printf 'BEFORE_C_AP relay=%s selected=%s\n' "$relay_bss" "$initial"
    in_ B wpa_cli -i wmbhsta0 list_networks
    printf 'GET_NETWORK_BSSID='; in_ B wpa_cli -i wmbhsta0 get_network 0 bssid
    in_ C test ! -e /sys/class/net/wmbh0
    echo STAGE_root_ap; parent_ap C "$1" wmbh0
    root_bss=$(in_ C cat /sys/class/net/wmbh0/address)
    [ "$root_bss" != "$relay_bss" ]
    echo STAGE_relay_supplicant; supplicant A; bridge_sta A
    parent_agent A "$AID" "$KEY_A" wl-low "$root_bss"
    echo STAGE_relay_reach; wait_ 25 reach A 10.77.0.1
    echo STAGE_leaf_reach; wait_ 25 reach B 10.77.0.1
    sta=$(in_ B cat /sys/class/net/wmbhsta0/address)
    if [ "$mode" = strong-fault ]; then
        echo ROOT_AP_STATUS; in_ C hostapd_cli -p "/var/run/hostapd-$1" -i wmbh0 status | grep -E "^(state|freq|bssid|ssid)=" || true
        scan=
        for attempt in $(seq 1 10); do
            scan=$(in_ B iw dev wmbhsta0 scan freq 2412 2>/tmp/ca-scan-error | awk '
                /^BSS / { mac=$2; sub(/\(.*/, "", mac) }
                /signal:/ { if(mac!="") print mac, $2 }
            ')
            printf 'SCAN_NL80211_ATTEMPT=%d\n%s\n' "$attempt" "$scan"
            printf '%s\n' "$scan" | grep -Fq "$root_bss" && printf '%s\n' "$scan" | grep -Fq "$relay_bss" && break
            sleep 0.5
        done
        printf '%s\n' "$scan" | awk -v root="$root_bss" -v relay="$relay_bss" '
            $1==root {r=$2; seenr=1} $1==relay {a=$2; seena=1}
            END {if (!seenr || !seena || r-a<15) exit 1;
                 printf "SCAN_ROOT_STRONGER root_dbm=%d relay_dbm=%d delta_db=%d\n", r,a,r-a}' || return 1
        still=$(in_ B iw dev wmbhsta0 link | awk '/^Connected to/{print $3}')
        [ "$still" = "$relay_bss" ] || { echo "SOURCE_LEFT_BEFORE_TRIAL=$still"; return 1; }
    fi
    if [ "$mode" = fault ] || [ "$mode" = strong-fault ]; then
        port=$(in_ C bridge fdb show br br-mesh | awk -v mac="$sta" '$1==mac && /master br-mesh/{print $3}')
        case "$port" in wmbh0.sta[0-9]*) ;; *) echo BAD_FDB_PORT="$port"; return 1;; esac
        in_ C nft add table netdev parent_path || return 1
        in_ C nft "add chain netdev parent_path input { type filter hook ingress device $port priority -100; }" || return 1
        in_ C nft 'add rule netdev parent_path input ip saddr 10.77.0.3 icmp type echo-request meta mark set 777 counter' || return 1
        in_ C nft add table inet parent_fault || return 1
        in_ C nft 'add chain inet parent_fault input { type filter hook input priority -100; }' || return 1
        in_ C nft 'add rule inet parent_fault input ip saddr 10.77.0.3 icmp type echo-request meta mark != 777 counter drop' || return 1
        reach B 10.77.0.1 || return 1
        in_ C nft list chain netdev parent_path input | grep -Eq 'counter packets [1-9][0-9]* bytes' || return 1
        in_ C nft list chain inet parent_fault input | grep -q 'counter packets 0 bytes' || return 1
        echo "CANDIDATE_FAULT_ACTIVE old_port=$port new_path_dropped=0"
    fi
    boot=$(cat /proc/sys/kernel/random/boot_id)
    in_ C sh -ec "umask 077
        printf '%s\n' '$AID 1 $KEY_A' '$BID 1 $KEY_B' > /etc/wmeshd/agents.txt
        printf '%s\n' '{\"boot_id\":\"$boot\",\"stations\":[{\"node_id\":\"$BID\",\"station_mac\":\"$sta\"}]}' >/tmp/stations
        WMESH_AP_MODE=root /root/cameshd controller -net '$NET' -id '$CID' -agents /etc/wmeshd/agents.txt \
        -state /tmp/state -status /tmp/status.json -protocol-v3-experimental -auto-parent-experimental \
        -remote-parent-proof-experimental -parent-stations-file /tmp/stations </dev/null >/tmp/wmeshd.log 2>&1 &
        echo \$! >/tmp/run/wmeshd.pid"
    echo STAGE_controller; echo "CANDIDATE_ADDED root=$root_bss relay=$relay_bss station=$sta"
    wait_ 90 parent_reconciled
    in_ C grep parent-trial /tmp/wmeshd.log
    in_ B iw dev wmbhsta0 link | sed -n '1,4p'
}

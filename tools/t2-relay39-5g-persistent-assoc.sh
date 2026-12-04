#!/bin/sh
# Persistent dedicated 5 GHz SAE association owner on T2 .39. The separate
# route service owns all L3 state. This script never adds a route or bridge.
set -eu
set +x
umask 077

action=${1:-status}
trial_id=${2:-}
run_dir=/tmp/run/wmesh-relay39-5g-assoc-persistent
active=$run_dir/active
owner=$run_dir/owner
lock=$run_dir/stop.lock
create_started=$run_dir/create.started
ifname=wmbhsta1
global=/var/run/wpa_supplicantglobal
sae_file=/etc/wmeshd/relay39-standby5g.sae
sae_sha=d79cfcc2368a31d831d9954d751e6a76bf6c92152d89a1bc9320275850c60229
root_bssid=06:03:7f:12:37:37
root_freq=5745

die() { echo "relay39_5g_error=$1" >&2; exit 1; }
quarantine() { : > "$run_dir/quarantined"; echo "relay39_5g_quarantined=$1" >&2; exit 2; }
field() { sed -n "s/^$1=//p" | head -n 1; }
ctl() { wpa_cli -g "$global" raw "$1" 2>/dev/null | tail -n 1; }
sta() { wpa_cli -i "$ifname" "$@" 2>/dev/null | sed "1{/^Selected interface /d;}"; }

configured() {
	networks=$(sta list_networks 2>/dev/null) || return 1
	netid=$(printf '%s\n' "$networks" | awk -v b="$root_bssid" '$2=="wmesh-bh" && tolower($3)==b {print $1; exit}')
	case "$netid" in ''|*[!0-9]*) return 1;; esac
	[ "$(sta get_network "$netid" key_mgmt | tail -n 1)" = SAE ] &&
	[ "$(sta get_network "$netid" ieee80211w | tail -n 1)" = 2 ]
}

owned() {
	[ -f "$owner" ] && [ ! -L "$owner" ] &&
	[ -e "/sys/class/net/$ifname" ] &&
	[ "$(cat /sys/class/net/$ifname/ifindex)" = "$(cat "$owner")" ] &&
	[ "$(readlink /sys/class/net/$ifname/phy80211 | sed 's@.*/@@')" = phy2 ]
}
ownerless_intent() {
	[ -f "$create_started" ] && [ ! -L "$create_started" ] && [ ! -e "$owner" ] || return 1
	read -r boot started < "$create_started" || return 1
	[ "$boot" = "$(cat /proc/sys/kernel/random/boot_id)" ] || return 1
	case "$started" in ''|*[!0-9]*) return 1;; esac
	now=$(date +%s)
	[ "$started" -le "$now" ] && [ "$now" -le "$((started + 20))" ] &&
	[ "$(readlink /sys/class/net/$ifname/phy80211 | sed 's@.*/@@')" = phy2 ]
}
ap_owned() {
	[ -f "$run_dir/ap.owner" ] && [ ! -L "$run_dir/ap.owner" ] || return 1
	[ "$(cat "$run_dir/ap.owner")" = "$(cat /sys/class/net/ath1/ifindex) $(cat /sys/class/net/ath1/address)" ] || return 1
	[ "$(readlink /sys/class/net/ath1/phy80211 | sed 's@.*/@@')" = phy2 ] || return 1
	wireless=$(uci export wireless) || return 1
	[ "$(printf '%s\n' "$wireless" | sha256sum | cut -d' ' -f1)" = "$(cat "$run_dir/wireless.sha")" ] || return 1
	info=$(iw dev ath1 info) || return 1
	[ "$(printf '%s\n' "$info" | sed -n 's/^[[:space:]]*ssid //p' | sha256sum | cut -d' ' -f1)" = "$(cat "$run_dir/ap-ssid.sha")" ] || return 1
	[ "$(uci -q get wireless.wifi1.channel)" = 149 ] || return 1
	[ "$(hostapd_cli -p /var/run/hostapd-wifi1 -i ath1 status 2>/dev/null | sed -n 's/^state=//p')" = ENABLED ] || return 1
	[ "$(hostapd_cli -p /var/run/hostapd-wifi1 -i ath1 status 2>/dev/null | sed -n 's/^freq=//p')" = 5745 ]
}

stop_trial() {
	[ -f "$active" ] || { echo 'stop_result=already_stopped'; return 0; }
	[ "$(cat "$active")" = "$trial_id" ] || die foreign_trial
	mkdir "$lock" 2>/dev/null || die stop_in_progress
	trap 'rmdir "$lock" 2>/dev/null || :' EXIT HUP INT TERM
	[ ! -f /tmp/run/wmesh-relay39-5g-route-persistent/owned.route ] &&
	[ ! -f /tmp/run/wmesh-relay39-5g-route-persistent/owned.addr ] || die route_owner_still_active
	if [ ! -e "/sys/class/net/$ifname" ]; then
		[ ! -e "$owner" ] || quarantine owned_interface_missing
	else
		if ! owned; then
			# A signal can arrive between netdev creation and writing its
			# ifindex. This marker is in the private trial directory.
			v4=$(ip -o -4 addr show dev "$ifname") || quarantine address_read_failed
			v6=$(ip -o -6 addr show dev "$ifname") || quarantine address6_read_failed
			r4=$(ip -4 route show dev "$ifname") || quarantine route4_read_failed
			r6=$(ip -6 route show dev "$ifname") || quarantine route6_read_failed
			ownerless_intent && [ -z "$v4" ] && [ -z "$v6" ] &&
			[ -z "$r4" ] && [ -z "$r6" ] || quarantine interface_owner_mismatch
			if [ -e "/sys/class/net/$ifname/master" ]; then
				ip link set "$ifname" nomaster || quarantine ownerless_bridge_detach_failed
				quarantine ownerless_bridge_detached
			fi
		fi
		ctl "IFNAME=$ifname REMOVE_NETWORK all" >/dev/null || :
		ctl "INTERFACE_REMOVE $ifname" >/dev/null || :
		# A hotplug script might have attached the trial interface despite
		# preflight. Detach this interface before deleting it.
		if [ -e "/sys/class/net/$ifname/master" ]; then
			ip link set "$ifname" nomaster || die bridge_detach_failed
		fi
		iw dev "$ifname" del >/dev/null 2>&1 || :
		[ ! -e "/sys/class/net/$ifname" ] || die interface_remove_failed
	fi
	rm -f "$owner" "$create_started" "$run_dir/ap.owner" "$run_dir/wireless.sha" "$run_dir/ap-ssid.sha"
	rm "$active"
	: > "$run_dir/stopped"
	echo 'stop_result=dedicated_sta_removed_no_forwarding_change'
}

case "$action" in
status)
	echo "active=$(cat "$active" 2>/dev/null || :)"
	echo "owned=$(owned && echo yes || echo no)"
	echo "quarantined=$([ -f "$run_dir/quarantined" ] && echo yes || echo no)"
	echo "state=$(sta status 2>/dev/null | field wpa_state || :)"
	;;
stop)
	[ -n "$trial_id" ] || trial_id=$(cat "$active" 2>/dev/null || :)
	[ -n "$trial_id" ] || die no_trial_id
	stop_trial
	;;
run)
	[ -f "$active" ] || die no_active_association
	trap 'exit 1' HUP INT TERM
	missing_control=0
	while [ -f "$active" ]; do
		[ ! -f "$run_dir/quarantined" ] || die guardian_quarantined_association
		owned || quarantine association_identity_changed
		ap_owned || die serving_ap_changed
		if [ -e "/sys/class/net/$ifname/master" ]; then
			ip link set "$ifname" nomaster || quarantine bridge_detach_failed
			[ ! -e "/sys/class/net/$ifname/master" ] || quarantine bridge_detach_unverified
			quarantine bridge_master_appeared
		fi
		status=$(sta status 2>/dev/null || :)
		if [ -n "$(printf '%s\n' "$status" | field wpa_state)" ] && configured; then
			missing_control=0
		else
			missing_control=$((missing_control + 1))
			[ "$missing_control" -lt 3 ] || die supplicant_control_lost
		fi
		sleep 3
	done
	;;
start)
	[ "$(id -u)" = 0 ] || die root_required
	case "$trial_id" in ''|*[!A-Za-z0-9_-]*) die invalid_trial_id;; esac
	case "$0" in /*) :;; *) die absolute_script_path;; esac
	[ ! -L "$run_dir" ] || die symlink_state
	if [ -f "$active" ]; then
		[ "$(cat "$active")" = "$trial_id" ] && owned && ap_owned || quarantine existing_association_identity_changed
		status=$(sta status 2>/dev/null || :)
		[ -n "$(printf '%s\n' "$status" | field wpa_state)" ] && configured || die existing_supplicant_config_missing
		echo 'result=existing_5ghz_sae_association'
		exit 0
	fi
	[ ! -e "$run_dir" ] || [ -f "$run_dir/stopped" ] || die unresolved_prior_state
	[ ! -e "$run_dir/quarantined" ] || die prior_quarantine_unresolved
	[ ! -e "/sys/class/net/$ifname" ] || die interface_exists
	[ "$(uci -q get wmesh.global.role)" = relay ] || die role_changed
	[ "$(cat /etc/wmeshd/relay39-standby5g.armed 2>/dev/null || :)" = "$sae_sha" ] || die device_not_armed
	[ "$(readlink /sys/class/net/ath1/phy80211 | sed 's@.*/@@')" = phy2 ] || die wifi1_phy_changed
	ath1_info=$(iw dev ath1 info 2>/dev/null) || die wifi1_info_failed
	printf '%s\n' "$ath1_info" | grep -q '^[[:space:]]*type AP$' || die wifi1_type_changed
	printf '%s\n' "$ath1_info" | grep -Fq 'channel 149 (5745 MHz), width: 80 MHz' || die wifi1_channel_changed
	[ "$(hostapd_cli -p /var/run/hostapd-wifi1 -i ath1 status 2>/dev/null | sed -n 's/^state=//p')" = ENABLED ] || die wifi1_ap_not_enabled
	[ "$(hostapd_cli -p /var/run/hostapd-wifi1 -i ath1 status 2>/dev/null | sed -n 's/^freq=//p')" = 5745 ] || die wifi1_ap_wrong_frequency
	[ "$(uci -q get wireless.wifi1.channel)" = 149 ] || die wifi1_not_pinned
	printf '%s\n' "$ath1_info" | grep -q 'channel 149 (5745 MHz), width: 80 MHz' || die wifi1_channel_changed
	printf '%s\n' "$ath1_info" | grep -q '^[[:space:]]*ssid ' || die wifi1_serving_ssid_missing
	# Every inactive-to-active admission is a new radio operation, including
	# one following a retained stopped marker. The active owner above handles
	# exact restart without imposing a no-client requirement.
	stations=$(iw dev ath1 station dump 2>/dev/null) || die wifi1_station_dump_failed
	hostapd_stations=$(hostapd_cli -p /var/run/hostapd-wifi1 -i ath1 all_sta 2>/dev/null) || die wifi1_hostapd_sta_read_failed
	[ -z "$stations" ] && [ -z "$hostapd_stations" ] || die wifi1_has_clients_on_new_admission
	if grep -R -q 'wmbhsta1' /etc/config /etc/hotplug.d 2>/dev/null; then die interface_configured_elsewhere; fi
	[ -S "$global" ] || die supplicant_global_missing
	[ -f "$sae_file" ] && [ ! -L "$sae_file" ] &&
		[ "$(stat -c '%u:%a' "$sae_file")" = 0:600 ] &&
		[ "$(sha256sum "$sae_file" | cut -d' ' -f1)" = "$sae_sha" ] || die sae_file_invalid
	if [ -e "$run_dir" ]; then
		[ ! -e "$owner" ] || die stale_owner
		rm -f "$run_dir/stopped" "$run_dir/create.started"
	else
		mkdir -m 0700 "$run_dir" || die run_dir_create_failed
	fi
	printf '%s\n' "$trial_id" > "$active"
	trap 'sh "$0" stop "$trial_id" || :' EXIT
	trap 'exit 1' HUP INT TERM
	printf '%s %s\n' "$(cat /sys/class/net/ath1/ifindex)" "$(cat /sys/class/net/ath1/address)" > "$run_dir/ap.owner"
	wireless=$(uci export wireless) || die wireless_config_unreadable
	printf '%s\n' "$wireless" | sha256sum | cut -d' ' -f1 > "$run_dir/wireless.sha"
	printf '%s\n' "$ath1_info" | sed -n 's/^[[:space:]]*ssid //p' | sha256sum | cut -d' ' -f1 > "$run_dir/ap-ssid.sha"
	printf '%s %s %s %s\n' "$(cat /proc/sys/kernel/random/boot_id)" "$(date +%s)" "$$" "$(awk '{print $22}' /proc/$$/stat)" > "$create_started"
	iw phy phy2 interface add "$ifname" type managed || die create_failed
	printf '%s\n' "$(cat /sys/class/net/$ifname/ifindex)" > "$owner"
	chmod 0600 "$owner"
	owned || die interface_identity_mismatch
	[ -e "/proc/sys/net/ipv6/conf/$ifname/disable_ipv6" ] || die ipv6_guard_missing
	printf '1\n' > "/proc/sys/net/ipv6/conf/$ifname/disable_ipv6" || die ipv6_guard_failed
	# A hotplug handler can attach the just-created VIF before its first UP.
	# Keep it down, detach only our exact phy2/ifindex owner, then abort.
	if [ -e "/sys/class/net/$ifname/master" ]; then
		ip link set "$ifname" down || quarantine pre_up_down_failed
		owned || quarantine pre_up_identity_changed
		ip link set "$ifname" nomaster || quarantine pre_up_bridge_detach_failed
		quarantine pre_up_bridge_master
	fi
	ip link set "$ifname" up || die interface_up_failed
	if [ -e "/sys/class/net/$ifname/master" ]; then
		owned || quarantine post_up_identity_changed
		ip link set "$ifname" nomaster || quarantine post_up_bridge_detach_failed
		quarantine post_up_bridge_master
	fi
	cmd="INTERFACE_ADD $(printf '%s\t\t%s\t%s' "$ifname" nl80211 /var/run/wpa_supplicant)"
	[ "$(ctl "$cmd")" = OK ] || die supplicant_add_failed
	netid=$(sta add_network | tail -n 1) || die add_network_failed
	case "$netid" in ''|*[!0-9]*) die invalid_network_id;; esac
	[ "$(sta set_network "$netid" ssid '"wmesh-bh"' | tail -n 1)" = OK ] || die set_ssid_failed
	[ "$(sta set_network "$netid" key_mgmt SAE | tail -n 1)" = OK ] || die set_sae_failed
	# Pass the credential through stdin only; never place it in an argv or log.
	sae=$(cat "$sae_file")
	[ "${#sae}" -eq 64 ] || die sae_length_invalid
	printf 'SET_NETWORK %s sae_password "%s"\nQUIT\n' "$netid" "$sae" |
		wpa_cli -i "$ifname" >/dev/null 2>&1 || die set_secret_failed
	unset sae
	[ "$(sta set_network "$netid" ieee80211w 2 | tail -n 1)" = OK ] || die set_pmf_failed
	[ "$(sta set_network "$netid" pairwise CCMP | tail -n 1)" = OK ] || die set_pairwise_failed
	[ "$(sta set_network "$netid" group CCMP | tail -n 1)" = OK ] || die set_group_failed
	[ "$(sta set_network "$netid" bssid "$root_bssid" | tail -n 1)" = OK ] || die set_bssid_failed
	[ "$(sta set_network "$netid" scan_freq "$root_freq" | tail -n 1)" = OK ] || die set_scan_freq_failed
	[ "$(sta set_network "$netid" freq_list "$root_freq" | tail -n 1)" = OK ] || die set_freq_list_failed
	[ "$(sta enable_network "$netid" | tail -n 1)" = OK ] || die enable_network_failed
	i=0
	while [ "$i" -lt 20 ]; do
		s=$(sta status 2>/dev/null || :)
		[ "$(printf '%s\n' "$s" | field wpa_state)" = COMPLETED ] && break
		sleep 1
		i=$((i + 1))
	done
	[ "$(printf '%s\n' "$s" | field wpa_state)" = COMPLETED ] &&
	[ "$(printf '%s\n' "$s" | field bssid)" = "$root_bssid" ] &&
	[ "$(printf '%s\n' "$s" | field freq)" = "$root_freq" ] &&
	[ "$(printf '%s\n' "$s" | field key_mgmt)" = SAE ] || die association_not_verified
	[ -f "$active" ] && owned || die association_identity_changed
	if [ -e "/sys/class/net/$ifname/master" ]; then
		ip link set "$ifname" nomaster || die bridge_detach_failed
		die bridge_master_appeared
	fi
	trap - EXIT HUP INT TERM
	echo 'result=5ghz_sae_associated_without_forwarding'
	;;
*) die usage_start_stop_run_status;;
esac

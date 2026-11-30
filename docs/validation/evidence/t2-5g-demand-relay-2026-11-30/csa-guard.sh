#!/bin/sh
# One-shot QSDK T2 relay wifi1 CSA trial. Stage at /tmp/t2-relay-wifi1-channel-guarded-v13.sh.
# It changes only ath1's live channel 116/80 -> 149/80 via hostapd chan_switch.
# Stop or the detached watchdog restores 116/80. No UCI or wifi reload call.
# Start from a root-Ethernet-to-relay-Ethernet SSH session, then write
# root:0600 /tmp/wmeshd-relay-ethernet-proof with exact lines:
# verified=1, access=relay-eth0-ssh, peer=192.168.24.250,
# relay_eth0=192.168.24.252, and the session's ssh_connection= value.
# Run a separate root-to-relay 100 ms probe.
set -eu
set +x
umask 077

action=${1:-status}
trial_id=${2:-}
run_dir=/tmp/run/wmeshd-relay-wifi1-csa-v13
old_run_dir=/tmp/run/wmeshd-relay-wifi1-csa-v12
active=$run_dir/active
ready=$run_dir/watch.ready
lock=$run_dir/restore.lock
proof=/tmp/wmeshd-relay-ethernet-proof
phase_log=/root/wmeshd-relay-wifi1-csa-v13-phases.log
net=/sys/class/net
hostapd=/var/run/hostapd-wifi1

die() { echo "wifi1_csa_error=$1" >&2; exit 1; }
phase() {
	printf '%s uptime=%s phase=%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
		"$(awk '{print $1}' /proc/uptime)" "$1" >> "$phase_log"
	sync
}
field() { sed -n "s/^$1=//p"; }
ap_status() { hostapd_cli -p "$hostapd" -i ath1 status 2>/dev/null; }
ap_mac() { cat "$net/ath1/address" 2>/dev/null; }
ap_phy() { readlink "$net/ath1/phy80211" 2>/dev/null | sed 's@.*/@@'; }
ap_ifindex() { cat "$net/ath1/ifindex" 2>/dev/null; }
exact_channel() {
	want_ch=$1 want_freq=$2 want_center=$3 want_idx=$4
	s=$(ap_status) || return 1
	[ "$(printf '%s\n' "$s" | field state)" = ENABLED ] &&
		[ "$(printf '%s\n' "$s" | field channel)" = "$want_ch" ] &&
		[ "$(printf '%s\n' "$s" | field freq)" = "$want_freq" ] &&
		[ "$(printf '%s\n' "$s" | field secondary_channel)" = 1 ] &&
		[ "$(printf '%s\n' "$s" | field he_oper_chwidth)" = 1 ] &&
		[ "$(printf '%s\n' "$s" | field he_oper_centr_freq_seg0_idx)" = "$want_idx" ] &&
		iw dev ath1 info 2>/dev/null | grep -Fq \
			"channel $want_ch ($want_freq MHz), width: 80 MHz, center1: $want_center MHz"
}
identity() {
	[ -f "$run_dir/identity" ] || return 1
	read -r want_boot want_mac want_phy want_ifindex < "$run_dir/identity" || return 1
	[ "$(cat /proc/sys/kernel/random/boot_id)" = "$want_boot" ] &&
		[ "$(ap_mac)" = "$want_mac" ] && [ "$(ap_phy)" = "$want_phy" ] &&
		[ "$(ap_ifindex)" = "$want_ifindex" ]
}
switch_channel() {
	freq=$1 center=$2
	response=$(hostapd_cli -p "$hostapd" -i ath1 chan_switch 5 "$freq" \
		sec_channel_offset=1 "center_freq1=$center" bandwidth=80 vht 2>/dev/null) || return 1
	[ "$response" = OK ]
}
radio_fallback() {
	sta=$(wpa_cli -i wmbhsta0 status 2>/dev/null) || return 1
	[ "$(printf '%s\n' "$sta" | field wpa_state)" = COMPLETED ] &&
		[ "$(printf '%s\n' "$sta" | field bssid)" = 02:03:7f:12:dd:df ] &&
		[ "$(printf '%s\n' "$sta" | field freq)" = 6595 ] &&
		[ "$(printf '%s\n' "$sta" | field ip_address)" = 10.98.98.2 ] &&
		ip -o -4 addr show dev wmbhsta0 | grep -q '10\.98\.98\.2/30' &&
		ip route get 10.98.98.1 | grep -q 'dev wmbhsta0 src 10\.98\.98\.2' &&
		ping -c 1 -W 2 -I 10.98.98.2 10.98.98.1 >/dev/null 2>&1
}
wait_channel() {
	ch=$1 freq=$2 center=$3 idx=$4
	i=0
	while [ "$i" -lt 20 ]; do
		exact_channel "$ch" "$freq" "$center" "$idx" && return 0
		sleep 1
		i=$((i + 1))
	done
	return 1
}
restore_once() {
	[ -f "$active" ] || return 0
	[ "$(cat "$active")" = "$trial_id" ] || { phase foreign_active; return 2; }
	if ! mkdir "$lock" 2>/dev/null; then return 1; fi
	trap 'rmdir "$lock" 2>/dev/null || :' EXIT HUP INT TERM
	if ! identity; then phase identity_mismatch; : > "$run_dir/quarantined"; return 2; fi
	uci export wireless > "$run_dir/current-uci" || return 1
	if ! cmp -s "$run_dir/uci.backup" "$run_dir/current-uci"; then
		phase uci_changed; : > "$run_dir/quarantined"; return 2
	fi
	if exact_channel 116 5580 5610 122; then
		phase baseline_restored
	else
		# A failed CSA can leave the AP at the target frequency with a
		# transient width or center. Restore from either expected frequency.
		current=$(ap_status) || { phase ap_status_missing; return 1; }
		[ "$(printf '%s\n' "$current" | field state)" = ENABLED ] || {
			phase ap_disabled; return 1;
		}
		case "$(printf '%s\n' "$current" | field freq)" in
			5580|5745) :;;
			*) phase unexpected_channel; : > "$run_dir/quarantined"; return 2;;
		esac
		phase before_restore_csa
		switch_channel 5580 5610 && wait_channel 116 5580 5610 122 || {
			phase restore_retry; return 1;
		}
		phase baseline_restored
	fi
	: > "$run_dir/restored"
	rm -f "$active"
	echo 'restore_result=wifi1_116_80_uci_unchanged'
}

case "$action" in
status)
	echo "active=$(cat "$active" 2>/dev/null || :)"
	echo "restored=$([ -f "$run_dir/restored" ] && echo yes || echo no)"
	echo "quarantined=$([ -f "$run_dir/quarantined" ] && echo yes || echo no)"
	echo "channel=$(ap_status | field channel | head -n 1)"
	exit 0
	;;
stop)
	[ -n "$trial_id" ] || trial_id=$(cat "$active" 2>/dev/null || :)
	[ -n "$trial_id" ] || die no_active_trial
	restore_once
	exit $?
	;;
watch)
	[ -n "$trial_id" ] || die missing_trial_id
	delay=${3:?set watchdog delay}
	case "$delay" in ''|*[!0-9]*) die invalid_delay;; esac
	[ "$delay" -ge 30 ] && [ "$delay" -le 300 ] || die invalid_delay
	[ -f "$active" ] && [ "$(cat "$active")" = "$trial_id" ] || die no_active_trial
	phase watchdog_ready
	printf '%s\n' "$$" > "$ready"
	sync
	sleep "$delay"
	while [ -f "$active" ]; do
		if sh "$0" stop "$trial_id"; then exit 0; else rc=$?; fi
		[ "$rc" -ne 2 ] || { phase rollback_quarantined; exit 2; }
		sleep 2
	done
	;;
start)
	[ "$(id -u)" = 0 ] || die root_required
	[ "$(uci -q get wmesh.global.role)" = relay ] || die role_mismatch
	printf '%s\n' "${SSH_CONNECTION:-}" | grep -Eq \
		'^192\.168\.24\.250 [0-9]+ 192\.168\.24\.252 22$' || die ethernet_ssh_session_required
	case "$0" in /*) :;; *) die absolute_script_path;; esac
	case "$trial_id" in ''|*[!A-Za-z0-9_-]*) die invalid_trial_id;; esac
	delay=${WATCHDOG_SECONDS:-180}
	case "$delay" in ''|*[!0-9]*) die invalid_delay;; esac
	[ "$delay" -ge 30 ] && [ "$delay" -le 300 ] || die invalid_delay
	[ ! -e "$run_dir" ] && [ ! -L "$run_dir" ] || die stale_trial_directory
	[ ! -e "$old_run_dir/active" ] && [ ! -e "$old_run_dir/quarantined" ] &&
		[ -f "$old_run_dir/restored" ] || die prior_trial_unresolved
	[ -f "$proof" ] && [ ! -L "$proof" ] &&
		[ "$(stat -c '%u:%a' "$proof" 2>/dev/null)" = 0:600 ] || die ethernet_proof_missing
	grep -qxF 'verified=1' "$proof" &&
		grep -qxF 'access=relay-eth0-ssh' "$proof" &&
		grep -qxF 'peer=192.168.24.250' "$proof" &&
		grep -qxF 'relay_eth0=192.168.24.252' "$proof" &&
		grep -qxF "ssh_connection=$SSH_CONNECTION" "$proof" || die ethernet_proof_invalid
	age=$(( $(date +%s) - $(stat -c '%Y' "$proof") ))
	[ "$age" -ge 0 ] && [ "$age" -le 120 ] || die ethernet_proof_stale
	[ "$(cat "$net/eth0/carrier" 2>/dev/null)" = 1 ] &&
		ip route get 192.168.24.250 | grep -q 'dev eth0 src 192\.168\.24\.252' &&
		ip route show default | grep -q 'dev eth0' || die ethernet_management_missing
	[ "$(cat /proc/sys/kernel/random/boot_id)" != '' ] || die boot_id_missing
	[ "$(ap_phy)" = phy2 ] || die wifi1_phy_mismatch
	[ "$(ap_mac)" != '' ] && [ "$(ap_ifindex)" != '' ] &&
		exact_channel 116 5580 5610 122 || die baseline_channel_mismatch
	stations=$(iw dev ath1 station dump 2>/dev/null) || die station_query_failed
	hostapd_stations=$(hostapd_cli -p "$hostapd" -i ath1 all_sta 2>/dev/null) || die hostapd_station_query_failed
	[ -z "$(printf '%s\n' "$stations" | grep '^Station ' || :)" ] &&
		[ -z "$hostapd_stations" ] || die ath1_has_station
	[ -z "$(uci changes wireless 2>/dev/null)" ] || die pending_wireless_changes
	[ "$(uci -q get wireless.wifi1.channel)" = auto ] || die wifi1_uci_channel_mismatch
	[ "$(uci -q get wmesh.global.backhaul_radio)" = wifi2 ] &&
		[ "$(uci -q get wmesh.global.backhaul_freq)" = 6595 ] || die fallback_config_mismatch
	radio_fallback || die radio_fallback_missing
	[ ! -L "$phase_log" ] || die phase_log_symlink
	touch "$phase_log" && chmod 0600 "$phase_log" || die phase_log_create
	mkdir -m 0700 "$run_dir" || die run_dir_create
	uci export wireless > "$run_dir/uci.backup" || die uci_backup_failed
	chmod 0600 "$run_dir/uci.backup"
	printf '%s %s %s %s\n' "$(cat /proc/sys/kernel/random/boot_id)" \
		"$(ap_mac)" "$(ap_phy)" "$(ap_ifindex)" > "$run_dir/identity"
	printf '%s\n' "$trial_id" > "$active"
	phase active_written
	command -v setsid >/dev/null 2>&1 && detach=setsid || detach=nohup
	command -v "$detach" >/dev/null 2>&1 || die detach_command_missing
	$detach sh "$0" watch "$trial_id" "$delay" > "$run_dir/watch.log" 2>&1 </dev/null &
	watch_pid=$!
	i=0
	while [ "$i" -lt 5 ]; do
		[ "$(cat "$ready" 2>/dev/null || :)" = "$watch_pid" ] && break
		sleep 1
		i=$((i + 1))
	done
	[ "$(cat "$ready" 2>/dev/null || :)" = "$watch_pid" ] &&
		kill -0 "$watch_pid" 2>/dev/null || die watchdog_not_ready
	phase watchdog_armed
	trap 'rc=$?; trap - EXIT; if [ "$rc" -ne 0 ]; then sh "$0" stop "$trial_id" || :; fi' EXIT
	phase before_target_csa
	switch_channel 5745 5775 || die target_csa_failed
	wait_channel 149 5745 5775 155 || die target_not_verified
	radio_fallback || die radio_fallback_lost
	phase target_verified
	trap - EXIT
	echo 'result=wifi1_149_80_watchdog_armed_uci_unchanged'
	echo "watchdog_pid=$watch_pid watchdog_seconds=$delay trial_id=$trial_id"
	;;
*) die usage_start_stop_watch_status;;
esac

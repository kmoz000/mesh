#!/bin/sh
# T2 single-link fault measurement. Run only after separate relay-arm and
# root/relay baseline checks. The default mode is dry: no deauthentication or
# recovery action is sent. Actual faults require an explicit execute marker.
set -eu
set +x
umask 077

root_bssid=02:03:7f:12:dd:df
relay_mac=00:03:7f:12:1b:1b
root_ip=10.98.98.1
relay_ip=10.98.98.2
probe=${WMESH_DEAUTH_PROBE:-/tmp/wmesh-t2-probe-1h-arm64}
capture=${WMESH_DEAUTH_CAPTURE:-/tmp/wmesh-field-ai-capture-1h-arm64}
status_json=${WMESH_DEAUTH_STATUS:-/tmp/wmesh-status.json}
state_base=${WMESH_DEAUTH_STATE_BASE:-/tmp/run}
action=${1:-}
trial_id=${2:-}

die() { printf 'deauth_campaign_error=%s\n' "$1" >&2; exit 1; }
uptime() { awk '{print $1}' /proc/uptime; }
boot() { cat /proc/sys/kernel/random/boot_id; }
mark() { printf '%s boot=%s uptime_s=%s utc=%s\n' "$1" "$(boot)" "$(uptime)" "$(date -u +%Y-%m-%dT%H:%M:%SZ)"; }
elapsed_ge() { awk -v now="$(uptime)" -v start="$1" -v seconds="$2" 'BEGIN { exit !(now-start>=seconds) }'; }
daemon_hash() {
    set -- $(pidof wmeshd)
    [ "$#" -eq 1 ] || return 1
    sha256sum "/proc/$1/exe" 2>/dev/null | awk '{print $1}'
}
valid_id() { case "$1" in ''|*[!A-Za-z0-9_-]*) return 1;; esac; [ "${#1}" -le 32 ]; }
valid_number() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
state_dir() { printf '%s/wmesh-deauth-%s' "$state_base" "$trial_id"; }
root_station() { hostapd_cli -p /var/run/hostapd-wifi2 -i wmbh0 sta "$relay_mac" 2>/dev/null; }
relay_status() { wpa_cli -p /var/run/wpa_supplicant -i wmbhsta0 status 2>/dev/null; }
relay_associated() {
    s=$(relay_status) || return 1
    printf '%s\n' "$s" | grep -qx 'wpa_state=COMPLETED' &&
    printf '%s\n' "$s" | grep -qx "bssid=$root_bssid" &&
    printf '%s\n' "$s" | grep -qx 'ssid=wmesh-bh' &&
    printf '%s\n' "$s" | grep -qx 'key_mgmt=SAE'
}
underlay() {
    [ "$(cat /sys/class/net/eth0/carrier 2>/dev/null)" = 1 ] &&
    ip -4 route show default | grep -q 'dev eth0' &&
    ip -o link show dev wantastic0 | grep -q 'UP'
}
root_healthy() {
    root_station | grep -Fq '[AUTHORIZED]' &&
    ping -I "$root_ip" -c 1 -W 1 "$relay_ip" >/dev/null 2>&1
}
relay_healthy() {
    relay_associated &&
    ping -I "$relay_ip" -c 1 -W 1 "$root_ip" >/dev/null 2>&1
}
root_preflight() {
    [ "$(id -u)" = 0 ] || die root_required
    [ "$(cat /sys/class/net/wmbh0/address 2>/dev/null)" = "$root_bssid" ] || die root_ap_identity
    iw dev wmbh0 info | grep -Fq 'channel 129 (6595 MHz), width: 160 MHz' || die root_ap_channel
    ip -4 addr show dev br-lan | grep -Fq "$root_ip/30" || die root_source_address
    [ -x "$probe" ] || die probe_missing
    [ -n "$(daemon_hash)" ] || die daemon_missing
    underlay || die root_underlay
    root_healthy || die root_path
}
relay_preflight() {
    [ "$(id -u)" = 0 ] || die root_required
    [ "$(cat /sys/class/net/wmbhsta0/address 2>/dev/null)" = "$relay_mac" ] || die relay_sta_identity
    iw dev wmbhsta0 info | grep -Fq 'channel 129 (6595 MHz), width: 160 MHz' || die relay_sta_channel
    ip -4 addr show dev wmbhsta0 | grep -Fq "$relay_ip/30" || die relay_source_address
    [ -x "$probe" ] && [ -x "$capture" ] && [ -f "$status_json" ] || die capture_missing
    [ -n "$(daemon_hash)" ] || die daemon_missing
    underlay || die relay_underlay
    relay_healthy || die relay_path
}
owned_state() {
    d=$(state_dir)
    [ -d "$d" ] && [ ! -L "$d" ] && [ "$(stat -c '%u:%a' "$d")" = '0:700' ] &&
    [ "$(cat "$d/boot" 2>/dev/null)" = "$(boot)" ] &&
    [ "$(cat "$d/id" 2>/dev/null)" = "$trial_id" ]
}
case "$action" in
root-preflight) root_preflight; mark root_preflight_ok; printf 'daemon_sha256=%s probe_sha256=%s\n' "$(daemon_hash)" "$(sha256sum "$probe" | awk '{print $1}')";;
relay-preflight) relay_preflight; mark relay_preflight_ok; printf 'daemon_sha256=%s probe_sha256=%s capture_sha256=%s\n' "$(daemon_hash)" "$(sha256sum "$probe" | awk '{print $1}')" "$(sha256sum "$capture" | awk '{print $1}')";;
relay-arm)
    valid_id "$trial_id" || die invalid_id
    seconds=${3:-}
    mode=${4:-dry}
    valid_number "$seconds" || die invalid_duration
    [ "$seconds" -ge 20 ] && [ "$seconds" -le 1200 ] || die duration_bounds
    [ "$mode" = dry ] || { [ "$mode" = actual ] && [ "${WMESH_DEAUTH_EXECUTE:-}" = YES ]; } || die actual_not_authorized
    relay_preflight
    d=$(state_dir)
    [ ! -e "$d" ] && [ ! -L "$d" ] || die stale_state
    mkdir -m 0700 "$d" || die mkdir
    printf '%s\n' "$trial_id" > "$d/id"
    boot > "$d/boot"
    daemon_hash > "$d/daemon.sha256"
    printf '%s\n' "$seconds" > "$d/duration"
    printf '%s\n' "$mode" > "$d/mode"
    mark relay_arm > "$d/events"
    start-stop-daemon -S -b -m -p "$d/watch.pid" -x /bin/sh -- "$0" relay-watch "$trial_id" > "$d/watch.log" 2>&1 || die watcher_start
    n=0
    while [ "$n" -lt 8 ] && [ ! -f "$d/ready" ]; do sleep 1; n=$((n+1)); done
    owned_state && [ -f "$d/ready" ] && kill -0 "$(cat "$d/watch.pid")" 2>/dev/null || die watcher_not_ready
    printf 'relay_guard_ready=yes id=%s mode=%s pid=%s\n' "$trial_id" "$mode" "$(cat "$d/watch.pid")";;
relay-watch)
    valid_id "$trial_id" && owned_state || die state_not_owned
    d=$(state_dir)
    seconds=$(cat "$d/duration")
    mode=$(cat "$d/mode")
    "$probe" -source "$relay_ip" -target "$root_ip" -interval 100ms -duration "${seconds}s" -wait 1s -output "$d/relay-probe.json" > "$d/probe.log" 2>&1 & probe_pid=$!
    "$capture" -status "$status_json" -interval 2s -duration "${seconds}s" -max-bytes 67108864 -output "$d/relay-status.jsonl" > "$d/capture.log" 2>&1 & capture_pid=$!
    trap 'kill "$probe_pid" "$capture_pid" 2>/dev/null || :' EXIT
    sleep 2
    kill -0 "$probe_pid" 2>/dev/null && kill -0 "$capture_pid" 2>/dev/null &&
        [ -e "$d/relay-status.jsonl" ] && [ -s "$status_json" ] || { : > "$d/abort"; die capture_not_running; }
    : > "$d/ready"
    mark relay_capture_started >> "$d/events"
    last=healthy; down_since=; recovered=0; restarted=0; started=$(uptime)
    while ! elapsed_ge "$started" "$seconds"; do
        [ "$(boot)" = "$(cat "$d/boot")" ] || { mark relay_boot_changed >> "$d/events"; : > "$d/abort"; break; }
        [ ! -f "$d/stop" ] || { mark relay_stopped >> "$d/events"; kill "$probe_pid" "$capture_pid" 2>/dev/null || :; break; }
        [ "$(daemon_hash)" = "$(cat "$d/daemon.sha256")" ] || { mark relay_daemon_changed >> "$d/events"; : > "$d/abort"; break; }
        if relay_healthy; then state=healthy; down_since=
        else state=down; [ -n "$down_since" ] || down_since=$(uptime); fi
        if [ "$state" != "$last" ]; then mark "relay_$state" >> "$d/events"; last=$state; fi
        printf '%s %s\n' "$(date -u +%s)" "$(uptime)" > "$d/heartbeat.tmp"
        mv "$d/heartbeat.tmp" "$d/heartbeat"
        if [ -n "$down_since" ] && elapsed_ge "$down_since" 10 && [ ! -f "$d/abort" ]; then
            mark relay_persistent_outage >> "$d/events"
            : > "$d/abort"
        fi
        if [ "$mode" = actual ] && [ -n "$down_since" ] && elapsed_ge "$down_since" 10 && [ "$recovered" -eq 0 ] &&
            [ "$(cat /sys/class/net/wmbhsta0/address 2>/dev/null)" = "$relay_mac" ]; then
            mark relay_reconnect_requested >> "$d/events"
            wpa_cli -p /var/run/wpa_supplicant -i wmbhsta0 reconnect > "$d/reconnect.reply" 2>&1 || :
            recovered=1
        fi
        if [ "$mode" = actual ] && [ -n "$down_since" ] && elapsed_ge "$down_since" 20 && [ "$restarted" -eq 0 ] && underlay; then
            mark relay_service_restart_requested >> "$d/events"
            /etc/init.d/wmeshd restart > "$d/restart.log" 2>&1 || :
            restarted=1
        fi
        sleep 1
    done
    wait "$probe_pid" || : > "$d/probe.failed"
    wait "$capture_pid" || : > "$d/capture.failed"
    mark relay_watch_done >> "$d/events"
    : > "$d/done";;
relay-status)
    valid_id "$trial_id" && owned_state || die state_not_owned
    d=$(state_dir)
    printf 'id=%s mode=%s ready=%s abort=%s done=%s watcher_alive=' "$trial_id" "$(cat "$d/mode")" "$([ -f "$d/ready" ] && printf yes || printf no)" "$([ -f "$d/abort" ] && printf yes || printf no)" "$([ -f "$d/done" ] && printf yes || printf no)"
    if kill -0 "$(cat "$d/watch.pid")" 2>/dev/null; then printf 'yes\n'; else printf 'no\n'; fi
    if [ -f "$d/ready" ] && [ ! -f "$d/abort" ] && [ ! -f "$d/done" ] &&
       kill -0 "$(cat "$d/watch.pid")" 2>/dev/null && [ -f "$d/heartbeat" ]; then
        read -r hb_utc hb_up < "$d/heartbeat"
        now_utc=$(date -u +%s)
        if valid_number "$hb_utc" && [ "$now_utc" -ge "$hb_utc" ] && [ "$((now_utc-hb_utc))" -le 3 ]; then
            printf 'receipt=%s:%s:%s:%s:%s\n' "$trial_id" "$(cat "$d/boot")" "$(cat "$d/watch.pid")" "$hb_utc" "$hb_up"
        fi
    fi
    tail -n 6 "$d/events";;
relay-stop)
    valid_id "$trial_id" && owned_state || die state_not_owned
    : > "$(state_dir)/stop"
    mark relay_stop_requested >> "$(state_dir)/events";;
root-arm)
    valid_id "$trial_id" || die invalid_id
    count=${3:-}
    mode=${4:-dry}
    relay_boot=${5:-}
    valid_number "$count" || die invalid_count
    [ "$count" -ge 1 ] && [ "$count" -le 10 ] || die count_bounds
    [ "$mode" = dry ] || { [ "$mode" = actual ] && [ "${WMESH_DEAUTH_EXECUTE:-}" = YES ]; } || die actual_not_authorized
    case "$relay_boot" in ????????-????-????-????-????????????) :;; *) die relay_boot_invalid;; esac
    root_preflight
    d=$(state_dir)
    [ ! -e "$d" ] && [ ! -L "$d" ] || die stale_state
    mkdir -m 0700 "$d" || die mkdir
    printf '%s\n' "$trial_id" > "$d/id"
    boot > "$d/boot"
    daemon_hash > "$d/daemon.sha256"
    printf '%s\n' "$mode" > "$d/mode"
    printf '%s\n' "$relay_boot" > "$d/relay.boot"
    printf '%s\n' "$count" > "$d/max"
    printf '1\n' > "$d/next"
    mark root_arm > "$d/events"
    printf 'root_armed=yes id=%s count=%s mode=%s boot=%s relay_boot=%s\n' "$trial_id" "$count" "$mode" "$(boot)" "$relay_boot";;
root-trial)
    valid_id "$trial_id" && owned_state || die state_not_owned
    d=$(state_dir)
    n=${3:-}; receipt=${4:-}
    valid_number "$n" || die invalid_trial_number
    [ "$n" = "$(cat "$d/next")" ] && [ "$n" -le "$(cat "$d/max")" ] || die trial_order
    [ ! -f "$d/abort" ] && [ ! -f "$d/done" ] || die previous_outage
    mode=$(cat "$d/mode")
    [ "$mode" = dry ] || [ "${WMESH_DEAUTH_EXECUTE:-}" = YES ] || die actual_not_authorized
    old_ifs=$IFS; IFS=:
    set -- $receipt
    IFS=$old_ifs
    [ "$#" -eq 5 ] || die relay_receipt_invalid
    [ "$1" = "$trial_id" ] && [ "$2" = "$(cat "$d/relay.boot")" ] || die relay_receipt_identity
    valid_number "$3" && valid_number "$4" || die relay_receipt_invalid
    now_utc=$(date -u +%s)
    [ "$now_utc" -ge "$4" ] && [ "$((now_utc-$4))" -le 15 ] || die relay_receipt_stale
    root_preflight
    [ "$(daemon_hash)" = "$(cat "$d/daemon.sha256")" ] || die root_daemon_changed
    out="$d/root-probe-$n.json"
    "$probe" -source "$root_ip" -target "$relay_ip" -interval 100ms -duration 20s -wait 1s -output "$out" > "$d/root-probe-$n.log" 2>&1 & probe_pid=$!
    trap ': > "$d/abort"; kill "$probe_pid" 2>/dev/null || :' EXIT
    mark "root_trial_${n}_probe_start" >> "$d/events"
    sleep 2
    kill -0 "$probe_pid" 2>/dev/null || { : > "$d/abort"; die root_probe_not_running; }
    now_utc=$(date -u +%s)
    [ "$now_utc" -ge "$4" ] && [ "$((now_utc-$4))" -le 5 ] || { : > "$d/abort"; die relay_receipt_stale_at_fault; }
    mark "root_trial_${n}_fault_command" >> "$d/events"
    if [ "$mode" = actual ]; then
        reply=$(hostapd_cli -p /var/run/hostapd-wifi2 -i wmbh0 deauthenticate "$relay_mac" 2>&1) || { : > "$d/abort"; die deauth_command_failed; }
        [ "$reply" = OK ] || { : > "$d/abort"; die deauth_reply; }
        fault_at=$(uptime)
        observed=no
        while ! elapsed_ge "$fault_at" 3; do
            if ! root_station | grep -Fq '[AUTHORIZED]'; then observed=yes; mark "root_trial_${n}_association_down" >> "$d/events"; break; fi
            usleep 100000
        done
        [ "$observed" = yes ] || { : > "$d/abort"; die association_drop_not_observed; }
    fi
    started=$(uptime)
    while ! elapsed_ge "$started" 10; do
        root_healthy && break
        usleep 100000
    done
    if ! root_healthy; then
        mark "root_trial_${n}_persistent_outage" >> "$d/events"
        : > "$d/abort"
    fi
    wait "$probe_pid" || { : > "$d/abort"; die root_probe_failed; }
    [ ! -f "$d/abort" ] || die persistent_outage_stop
    root_healthy || { : > "$d/abort"; die post_trial_baseline; }
    mark "root_trial_${n}_post_trial_baseline_ok" >> "$d/events"
    n=$((n+1)); printf '%s\n' "$n" > "$d/next"
    [ "$n" -le "$(cat "$d/max")" ] || : > "$d/done"
    trap - EXIT
    printf 'root_trial_done=yes next=%s mode=%s\n' "$n" "$mode";;
root-status)
    valid_id "$trial_id" && owned_state || die state_not_owned
    d=$(state_dir)
    printf 'id=%s mode=%s next=%s max=%s abort=%s done=%s\n' "$trial_id" "$(cat "$d/mode")" "$(cat "$d/next")" "$(cat "$d/max")" "$([ -f "$d/abort" ] && printf yes || printf no)" "$([ -f "$d/done" ] && printf yes || printf no)"
    tail -n 10 "$d/events";;
*) die invalid_action;;
esac

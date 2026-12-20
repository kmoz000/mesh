#!/bin/sh
# Ephemeral relay backhaul egress shaper for a single diagnostic A/B trial.
# Only wmbhsta0 root qdisc is touched. No UCI, radio, or persistent state.
set -eu
umask 077

action=${1:-}
id=${2:-}
iface=wmbhsta0
root_ip=10.98.98.1
relay_ip=10.98.98.2
root_bssid=02:03:7f:12:dd:df
state_root=${WMESH_QDISC_STATE_ROOT:-/tmp}
management_ip=${WMESH_QDISC_MGMT_IP:-10.255.255.38}
sys_root=${WMESH_QDISC_SYS_ROOT:-/sys}
proc_root=${WMESH_QDISC_PROC_ROOT:-/proc}

fail() { echo "qdisc_trial_error=$*" >&2; exit 1; }
case "$id" in ''|*[!A-Za-z0-9_-]*) fail invalid_id;; esac
[ "${#id}" -le 32 ] || fail invalid_id
dir="$state_root/wmesh-qdisc-$id"
boot() { cat "$proc_root/sys/kernel/random/boot_id"; }
qdisc() { tc -d qdisc show dev "$iface"; }
baseline_ok() { [ "$(qdisc)" = 'qdisc noqueue 0: root refcnt 2 ' ]; }
alive() {
    [ "$(boot)" = "$(cat "$dir/boot")" ] &&
    [ "$(cat "$sys_root/class/net/$iface/ifindex")" = "$(cat "$dir/ifindex")" ] &&
    [ "$(cat "$sys_root/class/net/$iface/address")" = "$(cat "$dir/mac")" ] &&
    ip -o -4 addr show dev "$iface" | grep -Fq "inet $relay_ip/30 " &&
    ip route get "$root_ip" from "$relay_ip" | grep -Fq "dev $iface" &&
    ip route get "$management_ip" | grep -Fq 'dev wantastic0' &&
    [ "$(cat "$sys_root/class/net/eth0/carrier")" = 1 ] &&
    wpa_cli -i "$iface" status | grep -qx 'wpa_state=COMPLETED' &&
    wpa_cli -i "$iface" status | grep -qx "bssid=$root_bssid" &&
    ping -I "$relay_ip" -c 1 -W 1 "$root_ip" >/dev/null 2>&1 &&
    ping -I wantastic0 -c 1 -W 1 "$management_ip" >/dev/null 2>&1
}
ready() {
    [ "$(id -u)" = 0 ] || fail root_required
    [ -x /usr/sbin/tc ] || command -v tc >/dev/null || fail tc_missing
    [ ! -e "$dir" ] || fail stale_id
    baseline_ok || fail unexpected_qdisc
    [ -z "$(tc filter show dev "$iface")" ] || fail existing_filter
    [ -z "$(tc class show dev "$iface")" ] || fail existing_class
    [ "$(cat "$sys_root/class/net/$iface/address")" = 00:03:7f:12:1b:1b ] || fail wrong_interface
    [ "$(cat "$sys_root/class/net/eth0/carrier")" = 1 ] || fail underlay_down
    ip -o -4 addr show dev "$iface" | grep -Fq "inet $relay_ip/30 " || fail wrong_address
    ip route get "$root_ip" from "$relay_ip" | grep -Fq "dev $iface" || fail wrong_radio_route
    ip route get "$management_ip" | grep -Fq 'dev wantastic0' || fail wrong_management_route
    wpa_cli -i "$iface" status | grep -qx 'wpa_state=COMPLETED' || fail disconnected
    wpa_cli -i "$iface" status | grep -qx "bssid=$root_bssid" || fail wrong_parent
    ping -I "$relay_ip" -c 1 -W 1 "$root_ip" >/dev/null 2>&1 || fail radio_probe
    ping -I wantastic0 -c 1 -W 1 "$management_ip" >/dev/null 2>&1 || fail management_probe
}
restore() {
    [ -f "$dir/baseline" ] || fail snapshot_missing
    [ -f "$dir/restored" ] && exit 0
    if ! mkdir "$dir/restore.lock" 2>/dev/null; then
        [ -f "$dir/restored" ] && exit 0
        fail restore_busy
    fi
    trap 'rmdir "$dir/restore.lock" 2>/dev/null || :' EXIT
    if ! baseline_ok; then tc qdisc del dev "$iface" root || fail delete_failed; fi
    qdisc > "$dir/restored.qdisc"
    cmp -s "$dir/baseline" "$dir/restored.qdisc" || fail restore_mismatch
    : > "$dir/restored"
    echo "restored=$id qdisc=noqueue"
}

case "$action" in
preflight) ready; echo 'preflight=ok qdisc=noqueue independent_management=yes';;
start)
    [ "${WMESH_QDISC_APPLY:-}" = YES ] || fail apply_gate
    case "$0" in /*) ;; *) fail absolute_script_path_required;; esac
    cap=${3:-}; seconds=${4:-}
    case "$cap:$seconds" in *[!0-9:]*|:*|*:) fail invalid_number;; esac
    [ "$cap" -ge 100 ] && [ "$cap" -le 2000 ] || fail cap_bounds
    [ "$seconds" -ge 30 ] && [ "$seconds" -le 150 ] || fail duration_bounds
    ready
    mkdir -m 0700 "$dir"
    qdisc > "$dir/baseline"
    boot > "$dir/boot"
    cat "$sys_root/class/net/$iface/ifindex" > "$dir/ifindex"
    cat "$sys_root/class/net/$iface/address" > "$dir/mac"
    printf '%s\n' "$seconds" > "$dir/seconds"
    printf '%s\n' "$cap" > "$dir/cap_mbit"
    : > "$dir/armed"
    completed=0
    trap '[ "$completed" = 1 ] || sh "$0" restore "$id" >/dev/null 2>&1 || :' EXIT HUP INT TERM
    start-stop-daemon -S -b -m -p "$dir/watch.pid" -x /bin/sh -- "$0" watch "$id" > "$dir/watch.log" 2>&1 || fail watcher_start
    n=0
    until [ -f "$dir/watch.ready" ] && kill -0 "$(cat "$dir/watch.pid")" 2>/dev/null; do
        n=$((n+1)); [ "$n" -le 8 ] || fail watcher_not_ready
        sleep 1
    done
    tc qdisc replace dev "$iface" root tbf rate "${cap}mbit" burst 512kb latency 20ms || fail attach_failed
    qdisc > "$dir/attached.qdisc"
    grep -q '^qdisc tbf ' "$dir/attached.qdisc" || fail attach_readback
    alive || fail path_changed_after_attach
    : > "$dir/active"
    completed=1
    trap - EXIT HUP INT TERM
    echo "trial=$id cap_mbit=$cap seconds=$seconds watchdog_pid=$(cat "$dir/watch.pid")"
    ;;
watch)
    [ -f "$dir/armed" ] || fail not_armed
    : > "$dir/watch.ready"
    n=0; seconds=$(cat "$dir/seconds")
    started=$(awk '{print int($1)}' "$proc_root/uptime")
    while [ "$(awk '{print int($1)}' "$proc_root/uptime")" -lt "$((started+seconds))" ]; do
        [ -f "$dir/restored" ] && exit 0
        if [ -f "$dir/active" ]; then
            if ! alive || ! qdisc | grep -q '^qdisc tbf '; then
                echo "watch_abort=path_or_qdisc_drift at_second=$n" >> "$dir/events"
                until sh "$0" restore "$id"; do sleep 1; done
                exit 0
            fi
        elif [ "$(awk '{print int($1)}' "$proc_root/uptime")" -ge "$((started+10))" ]; then
            echo "watch_abort=attach_timeout" >> "$dir/events"
            until sh "$0" restore "$id"; do sleep 1; done
            exit 0
        fi
        sleep 1; n=$((n+1))
    done
    echo "watch_abort=deadline" >> "$dir/events"
    until sh "$0" restore "$id"; do sleep 1; done
    ;;
restore) restore;;
status)
    [ -d "$dir" ] || fail state_missing
    echo "baseline=$(cat "$dir/baseline")"
    echo "current=$(qdisc)"
    echo "restored=$([ -f "$dir/restored" ] && echo yes || echo no)"
    tc -s qdisc show dev "$iface"
    ;;
*) fail 'usage: preflight|start|watch|restore|status ID [cap_mbit seconds]' ;;
esac

#!/bin/sh
# Router-local rollback guard for one cameshd trial. Install with the S14 hook.
set -eu
action=${1:-}
role=${2:-}
token=${3:-}
case "$role" in root|relay) ;; *) echo bad_role >&2; exit 2;; esac
case "$token" in ''|*[!0-9a-f]*) echo bad_token >&2; exit 2;; esac
[ "${#token}" -eq 16 ] || { echo bad_token_length >&2; exit 2; }

prefix=${CAMESHD_GUARD_TEST_ROOT:-}
case "$prefix" in '') ;; /*) [ "${CAMESHD_GUARD_TEST:-0}" = 1 ] || exit 2;; *) exit 2;; esac
p() { printf '%s%s\n' "$prefix" "$1"; }
state=$(p "/root/cameshd-rollout-$token")
active=$(p /etc/cameshd-rollout.active)
oldbin=$(p /usr/sbin/wmeshd)
newbin=$(p /usr/sbin/cameshd)
service=$(p /etc/init.d/wmeshd)
config=$(p /etc/config/wmesh)
hook=$(p /etc/init.d/cameshd-rollout-rollback)
stage=$(p "/tmp/cameshd-rollout-$token")
hash() { sha256sum "$1" | awk '{print $1}'; }
fail() { echo "$1" >&2; exit 1; }
uptime() {
    if [ "${CAMESHD_GUARD_TEST:-0}" = 1 ]; then date +%s
    else awk '{print int($1)}' /proc/uptime; fi
}
bootid() {
    if [ "${CAMESHD_GUARD_TEST:-0}" = 1 ]; then echo mock-boot
    else cat /proc/sys/kernel/random/boot_id; fi
}
check_active() {
    [ -f "$active" ] && [ "$(cat "$active")" = "$role $token" ] || fail active_mismatch
    [ -f "$state/ready" ] && [ "$(cat "$state/role")" = "$role" ] || fail state_mismatch
}
check_snapshot() {
    check_active
    for f in service config; do
        [ -f "$state/$f" ] && [ "$(hash "$state/$f")" = "$(cat "$state/$f.sha256")" ] || fail snapshot_corrupt
    done
    [ -f "$oldbin" ] && [ "$(hash "$oldbin")" = "$(cat "$state/oldbin.sha256")" ] || fail old_binary_drift
}
owned() { [ -f "$state/newbin.owned" ]; }
lock() {
    n=0
    until mkdir "$state/lock" 2>/dev/null; do
        n=$((n + 1)); [ "$n" -le 5 ] || fail lock_busy
        sleep 1
    done
    trap 'rmdir "$state/lock" 2>/dev/null || :' EXIT
}
service_action() { "$service" "$1"; }
restore() {
    # Copy/move is idempotent, so a boot or timer retry can finish an interrupted restore.
    for f in service config; do
        case "$f" in service) dest=$service;; config) dest=$config;; esac
        cp -p "$state/$f" "$dest.rollback.$token"
        mv -f "$dest.rollback.$token" "$dest"
        [ "$(hash "$dest")" = "$(cat "$state/$f.sha256")" ] || fail restore_hash
    done
    rm -f "$service.new.$token"
    if owned; then
        rm -f "$newbin" "$newbin.new.$token"
        [ ! -e "$newbin" ] || fail new_binary_remains
    fi
    [ "$(hash "$oldbin")" = "$(cat "$state/oldbin.sha256")" ] || fail old_binary_drift
    if [ "${CAMESHD_GUARD_BOOT:-0}" != 1 ]; then
        if [ -f "$state/old.running" ]; then service_action restart || fail old_restart_failed
        else service_action stop || fail old_stop_failed; fi
    fi
}
disarm() {
    rm -f "$active" "$state/watch.ready"
    "$hook" disable >/dev/null 2>&1 || :
    sync
}
case "$action" in
 preflight)
    [ ! -e "$active" ] || fail another_trial_active
    [ ! -e "$state" ] || fail token_reused
    [ -f "$oldbin" ] && [ -f "$service" ] && [ -f "$config" ] || fail old_install_missing
    [ ! -e "$newbin" ] || fail new_binary_preexists
    [ -x "$hook" ] || fail boot_hook_missing
    [ -L "$(p /etc/rc.d/S14cameshd-rollout-rollback)" ] || [ "${CAMESHD_GUARD_TEST:-0}" = 1 ] || fail boot_hook_not_enabled
    echo preflight_ok
    ;;
 arm)
    duration=${4:-}
    expected_old=${5:-}
    case "$duration" in ''|*[!0-9]*) fail bad_duration;; esac
    [ "$duration" -eq 240 ] || { [ "${CAMESHD_GUARD_TEST:-0}" = 1 ] && [ "$duration" -ge 2 ]; } || fail bad_duration
    sh "$0" preflight "$role" "$token" >/dev/null
    [ "$(hash "$oldbin")" = "$expected_old" ] || fail old_binary_unexpected
    mkdir -m 0700 "$state"
    printf '%s\n' "$role" > "$state/role"
    cp -p "$service" "$state/service"; hash "$state/service" > "$state/service.sha256"
    cp -p "$config" "$state/config"; hash "$state/config" > "$state/config.sha256"
    printf '%s\n' "$expected_old" > "$state/oldbin.sha256"
    if pidof wmeshd >/dev/null 2>&1 || [ "${CAMESHD_GUARD_TEST:-0}" = 1 ]; then : > "$state/old.running"; fi
    bootid > "$state/boot_id"
    now=$(uptime); printf '%s\n' "$((now + duration))" > "$state/deadline"
    : > "$state/ready"
    printf '%s %s\n' "$role" "$token" > "$active.new.$token"
    mv -f "$active.new.$token" "$active"
    sync
    echo "armed_deadline=$(cat "$state/deadline")"
    ;;
 watch)
    check_snapshot
    [ ! -e "$state/watch.ready" ] || fail watch_exists
    printf '%s\n' "$$" > "$state/watch.pid"
    : > "$state/watch.ready"
    sync
    while [ -f "$active" ] && [ ! -f "$state/committed" ] && [ ! -f "$state/rolled_back" ]; do
        if [ "$(bootid)" != "$(cat "$state/boot_id")" ] || [ "$(uptime)" -ge "$(cat "$state/deadline")" ]; then
            until sh "$0" rollback "$role" "$token"; do sleep 2; done
            exit 0
        fi
        sleep 1
    done
    ;;
 apply)
    expected_new=${4:-}; expected_service=${5:-}
    check_snapshot
    [ -f "$state/watch.ready" ] || fail watchdog_not_ready
    [ "$(bootid)" = "$(cat "$state/boot_id")" ] || fail boot_changed
    [ "$(( $(cat "$state/deadline") - $(uptime) ))" -gt 90 ] || { [ "${CAMESHD_GUARD_TEST:-0}" = 1 ] || fail deadline_too_close; }
    [ ! -e "$newbin" ] && [ ! -e "$state/applied" ] || fail already_applied
    [ "$(hash "$stage/bin/cameshd")" = "$expected_new" ] || fail staged_binary_hash
    [ "$(hash "$stage/files/etc/init.d/wmeshd")" = "$expected_service" ] || fail staged_service_hash
    : > "$state/newbin.owned" # Before the first possible new binary write.
    sync
    if ! (cp -p "$stage/bin/cameshd" "$newbin.new.$token" &&
          [ "$(hash "$newbin.new.$token")" = "$expected_new" ] &&
          mv -f "$newbin.new.$token" "$newbin" &&
          cp -p "$stage/files/etc/init.d/wmeshd" "$service.new.$token" &&
          mv -f "$service.new.$token" "$service" &&
          [ "$(hash "$service")" = "$expected_service" ] &&
          service_action restart); then
        sh "$0" rollback "$role" "$token" || :
        fail apply_failed
    fi
    printf '%s %s\n' "$expected_new" "$expected_service" > "$state/applied"
    sync
    echo applied
    ;;
 verify)
    check_snapshot
    [ -f "$state/applied" ] || fail not_applied
    read -r expected_new expected_service < "$state/applied"
    [ "$(hash "$newbin")" = "$expected_new" ] || fail new_binary_drift
    [ "$(hash "$service")" = "$expected_service" ] || fail service_drift
    service_action status >/dev/null || fail service_not_running
    if [ "${CAMESHD_GUARD_TEST:-0}" != 1 ]; then
        pids=$(pidof cameshd) || fail cameshd_process_missing
        case "$pids" in *' '*) fail duplicate_cameshd_process;; esac
        [ "$(readlink "/proc/$pids/exe")" = /usr/sbin/cameshd ] || fail process_executable_mismatch
        if pidof wmeshd >/dev/null 2>&1; then fail old_daemon_still_running; fi
    fi
    echo verified
    ;;
 rollback|boot)
    check_snapshot
    lock
    [ ! -f "$state/committed" ] || fail already_committed
    if [ ! -f "$state/rolled_back" ]; then
        if [ "$action" = boot ]; then CAMESHD_GUARD_BOOT=1; export CAMESHD_GUARD_BOOT; fi
        restore
        : > "$state/rolled_back"
        sync
    fi
    disarm
    echo rolled_back
    ;;
 commit)
    sh "$0" verify "$role" "$token" >/dev/null
    lock
    check_snapshot
    [ ! -f "$state/rolled_back" ] || fail already_rolled_back
    [ "$(uptime)" -lt "$(cat "$state/deadline")" ] || fail deadline_passed
    : > "$state/committed"
    sync
    disarm
    echo committed
    ;;
 *) echo 'usage: guard preflight|arm|watch|apply|verify|rollback|boot|commit role 16-hex-token [args]' >&2; exit 2;;
esac

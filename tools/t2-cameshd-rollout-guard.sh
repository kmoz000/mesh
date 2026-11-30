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
restart_helper="$stage/bin/cameshd-guard-exec"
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
regular_owned() {
    [ -f "$1" ] && [ ! -L "$1" ] || return 1
    [ "${CAMESHD_GUARD_TEST:-0}" = 1 ] || [ "$(stat -c %u "$1")" = 0 ]
}
watch_alive() {
    [ -f "$state/watch.ready" ] && [ -f "$state/watch.pid" ] || fail watchdog_not_ready
    wpid=$(cat "$state/watch.pid")
    case "$wpid" in ''|*[!0-9]*) fail watchdog_pid_invalid;; esac
    kill -0 "$wpid" 2>/dev/null || fail watchdog_dead
    if [ -r "/proc/$wpid/stat" ]; then
        process_state=$(awk '{print $3}' "/proc/$wpid/stat")
        [ "$process_state" != Z ] && [ "$process_state" != X ] || fail watchdog_dead
    fi
    if [ "${CAMESHD_GUARD_TEST:-0}" != 1 ]; then
        cmdline=$(tr '\000' ' ' < "/proc/$wpid/cmdline") || fail watchdog_cmdline_unreadable
        case "$cmdline" in *"t2-cameshd-rollout-guard.sh watch $role $token"*) ;; *) fail watchdog_pid_reused;; esac
    fi
}
lock() {
    n=0
    until mkdir "$state/lock" 2>/dev/null; do
        n=$((n + 1)); [ "$n" -le 10 ] || fail lock_busy
        if [ -f "$state/lock/owner" ]; then
            holder_boot= holder_pid=
            read -r holder_boot holder_pid < "$state/lock/owner" || :
            case "$holder_pid" in ''|*[!0-9]*) holder_pid=;; esac
            if { [ -z "$holder_pid" ] && { [ "$action" = boot ] || [ "$n" -ge 5 ]; }; } ||
               { [ -n "$holder_pid" ] && { [ "$holder_boot" != "$(bootid)" ] || ! kill -0 "$holder_pid" 2>/dev/null; }; }; then
                # Only a dead or previous-boot holder can be reclaimed.
                rm -f "$state/lock/owner"
                rm -f "$state/lock"/owner.new.*
                rmdir "$state/lock" 2>/dev/null || :
            fi
        elif [ "$action" = boot ] || [ "$n" -ge 5 ]; then
            # An owner-free directory can only be reclaimed after a grace period,
            # except at early boot before any new guard process is started.
            rm -f "$state/lock"/owner.new.*
            rmdir "$state/lock" 2>/dev/null || :
        fi
        sleep 1
    done
    printf '%s %s\n' "$(bootid)" "$$" > "$state/lock/owner.new.$$"
    mv -f "$state/lock/owner.new.$$" "$state/lock/owner"
    trap 'rm -f "$state/lock/owner" "$state/lock/owner.new.$$"; rmdir "$state/lock" 2>/dev/null || :' EXIT
}
service_action() { "$service" "$1"; }
check_restart_helper() {
    [ -x "$restart_helper" ] && [ ! -L "$restart_helper" ] &&
        [ -f "$state/helper.sha256" ] &&
        [ "$(hash "$restart_helper")" = "$(cat "$state/helper.sha256")" ] || fail restart_helper_untrusted
}
cancel_restart() {
    [ -f "$state/helper.sha256" ] || return 0
    if [ "${CAMESHD_GUARD_BOOT:-0}" = 1 ]; then return 0; fi
    check_restart_helper
    "$restart_helper" cancel "$state" || fail restart_group_not_cancelled
}
bounded_restart() {
    restart_mode=${1:-apply}
    if [ "${CAMESHD_GUARD_TEST:-0}" != 1 ] || [ -f "$state/helper.sha256" ]; then
        check_restart_helper
        if [ "$restart_mode" = apply ]; then
            restart_deadline=$(cat "$state/deadline")
        else
            restart_deadline=$(( $(uptime) + 20 ))
        fi
        if "$restart_helper" run "$state" "$service" "$restart_deadline"; then return 0; fi
        cancel_restart
        return 1
    fi
    # Existing host-only mock tests lack Linux process groups. Linux fault
    # tests stage the actual helper and exercise the production branch above.
    rm -f "$state/restart.result"
    (
        rc=0
        "$service" restart > "$state/restart.log" 2>&1 || rc=$?
        printf '%s\n' "$rc" > "$state/restart.result"
    ) &
    restart_pid=$!
    n=0
    while [ ! -f "$state/restart.result" ]; do
        n=$((n + 1))
        if [ "$n" -ge 100 ] || { [ "$restart_mode" = apply ] && [ "$(uptime)" -ge "$(cat "$state/deadline")" ]; }; then
            kill "$restart_pid" 2>/dev/null || :
            sleep .2
            kill -9 "$restart_pid" 2>/dev/null || :
            wait "$restart_pid" 2>/dev/null || :
            return 1
        fi
        sleep .2
    done
    wait "$restart_pid" 2>/dev/null || :
    [ "$(cat "$state/restart.result")" = 0 ]
}
restore() {
    # Config is never changed by this trial. Refuse foreign service/config edits.
    regular_owned "$config" && [ "$(hash "$config")" = "$(cat "$state/config.sha256")" ] || fail foreign_config
    regular_owned "$service" || fail foreign_service
    old_service=$(cat "$state/service.sha256")
    current_service=$(hash "$service")
    if [ "$current_service" != "$old_service" ]; then
        [ -f "$state/planned" ] && read -r expected_new expected_service < "$state/planned" || fail service_owner_unknown
        [ "$current_service" = "$expected_service" ] || fail foreign_service
    fi
    if owned && { [ -e "$newbin" ] || [ -L "$newbin" ]; }; then
        [ ! -L "$newbin" ] && [ "$(hash "$newbin")" = "$(cat "$state/newbin.owned")" ] || fail foreign_new_binary
    fi
    cp -p "$state/service" "$service.rollback.$token"
    mv -f "$service.rollback.$token" "$service"
    [ "$(hash "$service")" = "$old_service" ] || fail restore_hash
    rm -f "$service.new.$token"
    if owned; then
        rm -f "$newbin.new.$token"
        if [ -e "$newbin" ] || [ -L "$newbin" ]; then
            rm -f "$newbin"
        fi
        [ ! -e "$newbin" ] && [ ! -L "$newbin" ] || fail new_binary_remains
    fi
    [ "$(hash "$oldbin")" = "$(cat "$state/oldbin.sha256")" ] || fail old_binary_drift
    if [ "${CAMESHD_GUARD_BOOT:-0}" != 1 ]; then
        if [ -f "$state/old.running" ]; then bounded_restart rollback || fail old_restart_failed
        else service_action stop || fail old_stop_failed; fi
        if [ "${CAMESHD_GUARD_TEST:-0}" != 1 ]; then
            [ ! -f "$state/old.running" ] || {
                n=0
                until pidof wmeshd >/dev/null 2>&1; do
                    n=$((n + 1)); [ "$n" -lt 10 ] || fail old_process_missing
                    sleep 1
                done
            }
            if pidof cameshd >/dev/null 2>&1; then fail new_process_remains; fi
        fi
        if [ "${CAMESHD_GUARD_TEST:-0}" != 1 ] || [ "${CAMESHD_GUARD_TEST_PROCD_FENCE:-0}" = 1 ]; then
            check_restart_helper
            fence_oldbin=$oldbin
            [ "${CAMESHD_GUARD_TEST:-0}" != 1 ] || fence_oldbin=/usr/sbin/wmeshd
            "$restart_helper" fence "$state" "$fence_oldbin" 10 || fail old_procd_fence_failed
        fi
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
    regular_owned "$oldbin" && regular_owned "$service" && regular_owned "$config" || fail old_install_missing
    [ ! -e "$newbin" ] && [ ! -L "$newbin" ] || fail new_binary_preexists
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
    if [ "${CAMESHD_GUARD_TEST:-0}" != 1 ]; then
        ubus call service list '{"name":"wmeshd","verbose":true}' > "$state/procd.baseline" || fail procd_baseline_unavailable
        chmod 0600 "$state/procd.baseline"
        [ -s "$state/procd.baseline" ] || fail procd_baseline_empty
    fi
    if [ "$role" = root ]; then
        apservice=$(p /etc/init.d/wmeshd-root-ap)
        aphelper=$(p /usr/libexec/wmeshd-root-ap)
        regular_owned "$apservice" && regular_owned "$aphelper" || fail root_ap_missing
        hash "$apservice" > "$state/apservice.sha256"
        hash "$aphelper" > "$state/aphelper.sha256"
    fi
    printf '%s\n' "$expected_old" > "$state/oldbin.sha256"
    if pidof wmeshd >/dev/null 2>&1 || [ "${CAMESHD_GUARD_TEST:-0}" = 1 ]; then : > "$state/old.running"; fi
    bootid > "$state/boot_id"
    now=$(uptime); printf '%s\n' "$((now + duration))" > "$state/deadline"
    : > "$state/ready"
    sync
    nohup sh "$0" watch "$role" "$token" </dev/null > "$(p "/tmp/cameshd-watch-$token.log")" 2>&1 &
    n=0
    until [ -f "$state/watch.ready" ] && watch_alive; do
        n=$((n + 1)); [ "$n" -lt 30 ] || fail watchdog_start_failed
        sleep .1
    done
    printf '%s %s\n' "$role" "$token" > "$active.new.$token"
    mv -f "$active.new.$token" "$active"
    sync
    if [ "${CAMESHD_GUARD_TEST:-0}" = 1 ] && [ "${CAMESHD_GUARD_TEST_CUT:-}" = after_active ]; then
        kill -9 "$$"
    fi
    echo "armed_deadline=$(cat "$state/deadline")"
    ;;
 watch)
    [ -f "$state/ready" ] && [ "$(cat "$state/role")" = "$role" ] || fail state_mismatch
    [ "$(hash "$oldbin")" = "$(cat "$state/oldbin.sha256")" ] || fail old_binary_drift
    [ ! -e "$state/watch.ready" ] || fail watch_exists
    printf '%s\n' "$$" > "$state/watch.pid"
    : > "$state/watch.ready"
    sync
    n=0
    while [ ! -f "$active" ]; do
        n=$((n + 1)); [ "$n" -lt 50 ] || exit 0
        sleep .1
    done
    check_snapshot
    while [ -f "$active" ] && [ ! -f "$state/committed" ] && [ ! -f "$state/rolled_back" ]; do
        if [ "$(bootid)" != "$(cat "$state/boot_id")" ] || [ "$(uptime)" -ge "$(cat "$state/deadline")" ]; then
            cancel_restart || :
            until sh "$0" rollback "$role" "$token"; do sleep 2; done
            exit 0
        fi
        sleep 1
    done
    ;;
 apply)
    expected_new=${4:-}; expected_service=${5:-}; expected_helper=${6:-}
    check_snapshot
    lock
    check_snapshot
    watch_alive
    [ "$(bootid)" = "$(cat "$state/boot_id")" ] || fail boot_changed
    [ "$(( $(cat "$state/deadline") - $(uptime) ))" -gt 90 ] || { [ "${CAMESHD_GUARD_TEST:-0}" = 1 ] || fail deadline_too_close; }
    [ ! -e "$newbin" ] && [ ! -L "$newbin" ] && [ ! -e "$state/applied" ] || fail already_applied
    [ "$(hash "$stage/bin/cameshd")" = "$expected_new" ] || fail staged_binary_hash
    [ "$(hash "$stage/files/etc/init.d/wmeshd")" = "$expected_service" ] || fail staged_service_hash
    if [ "${CAMESHD_GUARD_TEST:-0}" != 1 ] || [ -n "$expected_helper" ]; then
        [ -x "$restart_helper" ] && [ ! -L "$restart_helper" ] &&
            [ "$(hash "$restart_helper")" = "$expected_helper" ] || fail staged_restart_helper_hash
        printf '%s\n' "$expected_helper" > "$state/helper.sha256"
    fi
    printf '%s %s\n' "$expected_new" "$expected_service" > "$state/planned"
    printf '%s\n' "$expected_new" > "$state/newbin.owned" # Before first binary write.
    sync
    if ! (cp -p "$stage/bin/cameshd" "$newbin.new.$token" &&
          [ "$(hash "$newbin.new.$token")" = "$expected_new" ] &&
          mv -f "$newbin.new.$token" "$newbin" &&
          cp -p "$stage/files/etc/init.d/wmeshd" "$service.new.$token" &&
          mv -f "$service.new.$token" "$service" &&
          [ "$(hash "$service")" = "$expected_service" ] &&
          bounded_restart); then
        rm -f "$state/lock/owner"; rmdir "$state/lock"; trap - EXIT
        sh "$0" rollback "$role" "$token" || :
        fail apply_failed
    fi
    printf '%s %s\n' "$expected_new" "$expected_service" > "$state/applied"
    sync
    if [ "$(uptime)" -ge "$(cat "$state/deadline")" ]; then
        rm -f "$state/lock/owner"; rmdir "$state/lock"; trap - EXIT
        sh "$0" rollback "$role" "$token" || :
        fail deadline_passed_during_apply
    fi
    echo applied
    ;;
 verify)
    check_snapshot
    [ -f "$state/applied" ] || fail not_applied
    read -r expected_new expected_service < "$state/applied"
    [ "$(hash "$newbin")" = "$expected_new" ] || fail new_binary_drift
    [ "$(hash "$service")" = "$expected_service" ] || fail service_drift
    [ "$(hash "$config")" = "$(cat "$state/config.sha256")" ] || fail config_drift
    if [ "$role" = root ]; then
        [ "$(hash "$(p /etc/init.d/wmeshd-root-ap)")" = "$(cat "$state/apservice.sha256")" ] || fail root_ap_service_drift
        [ "$(hash "$(p /usr/libexec/wmeshd-root-ap)")" = "$(cat "$state/aphelper.sha256")" ] || fail root_ap_helper_drift
    fi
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
    if [ "$action" != boot ]; then cancel_restart; fi
    lock
    if [ -f "$state/committed" ]; then
        [ "$action" = boot ] || fail already_committed
        disarm
        echo committed_boot_disarmed
        exit 0
    fi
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
    sh "$0" verify "$role" "$token" >/dev/null
    [ ! -f "$state/rolled_back" ] || fail already_rolled_back
    [ "$(uptime)" -lt "$(cat "$state/deadline")" ] || fail deadline_passed
    : > "$state/committed"
    sync
    disarm
    echo committed
    ;;
 *) echo 'usage: guard preflight|arm|watch|apply|verify|rollback|boot|commit role 16-hex-token [args]' >&2; exit 2;;
esac

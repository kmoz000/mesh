#!/bin/sh
# Unique-service, router-local cleanup guard for the QSDK procd dummy trial.
set -eu
action=${1:-}
token=${2:-}
case "$token" in ''|*[!0-9a-f]*) echo bad_token >&2; exit 2;; esac
[ "${#token}" -eq 16 ] || { echo bad_token_length >&2; exit 2; }
prefix=${CAMESHD_DUMMY_TEST_ROOT:-}
case "$prefix" in '') ;; /*) [ "${CAMESHD_DUMMY_TEST:-0}" = 1 ] || exit 2;; *) exit 2;; esac
p() { printf '%s%s\n' "$prefix" "$1"; }
service="cameshd-procd-trial-$token"
state=$(p "/root/cameshd-procd-dummy-$token")
active=$(p /etc/cameshd-procd-dummy.active)
hook=$(p /etc/init.d/cameshd-procd-dummy-cleanup)
guard_script=$(p /root/t2-procd-dummy-guard.sh)
trial_tmp=$(p "/tmp/cameshd-procd-dummy-$token")
ubus=${CAMESHD_DUMMY_TEST_UBUS:-ubus}
bootid() {
    if [ "${CAMESHD_DUMMY_TEST:-0}" = 1 ]; then echo mock-boot
    else cat /proc/sys/kernel/random/boot_id; fi
}
uptime() {
    if [ "${CAMESHD_DUMMY_TEST:-0}" = 1 ]; then date +%s
    else awk '{print int($1)}' /proc/uptime; fi
}
fail() { echo "$1" >&2; exit 1; }
list() { "$ubus" call service list "{\"name\":\"$service\",\"verbose\":true}"; }
absent() {
    value=$(list | tr -d '[:space:]') || return 1
    [ "$value" = '{}' ]
}
check_active() {
    [ -f "$active" ] && [ "$(cat "$active")" = "$token" ] &&
        [ -f "$state/ready" ] || fail marker_mismatch
}
watch_alive() {
    [ -f "$state/watch.pid" ] && [ -f "$state/watch.ready" ] || fail watch_missing
    pid=$(cat "$state/watch.pid")
    case "$pid" in ''|*[!0-9]*) fail watch_pid_invalid;; esac
    kill -0 "$pid" 2>/dev/null || fail watch_dead
    if [ -r "/proc/$pid/stat" ]; then
        process_state=$(awk '{print $3}' "/proc/$pid/stat")
        [ "$process_state" != Z ] && [ "$process_state" != X ] || fail watch_dead
    fi
}
cleanup() {
    # Serialize against late-start; retain the timer on cancellation failure.
    exec 9>"$state/transition.lock"
    flock -x 9 || fail transition_lock_failed
    : > "$state/disarming"
    if [ -f "$state/late.pending" ]; then
        [ -f "$state/restart.group" ] || fail late_owner_not_recorded
        [ -x "$trial_tmp/guard-exec" ] && [ ! -L "$trial_tmp/guard-exec" ] &&
            [ "$(sha256sum "$trial_tmp/guard-exec" | awk '{print $1}')" = "$(cat "$state/helper.sha256")" ] || fail late_helper_drift
        "$trial_tmp/guard-exec" cancel "$state" || fail late_action_not_cancelled
        [ ! -f "$state/restart.group" ] || fail late_group_still_owned
        rm -f "$state/late.pending"
    fi
    # This tool may delete only the name derived from its exact owner token.
    "$ubus" call service delete "{\"name\":\"$service\"}" >/dev/null 2>&1 || :
    absent || fail service_still_present
    [ -f "$guard_script" ] && [ ! -L "$guard_script" ] &&
        [ "$(sha256sum "$guard_script" | awk '{print $1}')" = "$(cat "$state/guard.sha256")" ] || fail guard_owner_drift
    [ -f "$hook" ] && [ ! -L "$hook" ] &&
        [ "$(sha256sum "$hook" | awk '{print $1}')" = "$(cat "$state/hook.sha256")" ] || fail boot_hook_owner_drift
    rm -f "$active" "$state/watch.ready"
    "$hook" disable >/dev/null 2>&1 || :
    sync
    [ ! -L "$trial_tmp" ] || fail trial_tmp_symlink
    rm -rf "$trial_tmp"
    rm -f "$guard_script" "$hook" "$(p /tmp/t2-procd-dummy-guard.sh)" "$(p /tmp/t2-procd-dummy-boot.sh)" "$(p "/tmp/cameshd-procd-dummy-$token.log")"
    rm -rf "$state"
}
case "$action" in
 preflight)
    [ ! -e "$active" ] && [ ! -L "$active" ] && [ ! -e "$state" ] || fail another_trial_active
    [ -x "$hook" ] || fail boot_hook_missing
    [ -L "$(p /etc/rc.d/S13cameshd-procd-dummy-cleanup)" ] || [ "${CAMESHD_DUMMY_TEST:-0}" = 1 ] || fail boot_hook_not_enabled
    absent || fail service_preexists
    echo preflight_ok
    ;;
 arm)
    duration=${3:-}
    case "$duration" in ''|*[!0-9]*) fail bad_duration;; esac
    [ "$duration" -eq 60 ] || { [ "${CAMESHD_DUMMY_TEST:-0}" = 1 ] && [ "$duration" -ge 2 ]; } || fail bad_duration
    sh "$0" preflight "$token" >/dev/null
    mkdir -m 0700 "$state"
    [ -f "$guard_script" ] && [ ! -L "$guard_script" ] || fail guard_missing
    sha256sum "$guard_script" | awk '{print $1}' > "$state/guard.sha256"
    sha256sum "$hook" | awk '{print $1}' > "$state/hook.sha256"
    [ -x "$trial_tmp/guard-exec" ] && [ ! -L "$trial_tmp/guard-exec" ] || fail helper_missing
    sha256sum "$trial_tmp/guard-exec" | awk '{print $1}' > "$state/helper.sha256"
    bootid > "$state/boot_id"
    now=$(uptime); printf '%s\n' "$((now + duration))" > "$state/deadline"
    : > "$state/ready"
    sync
    nohup sh "$0" watch "$token" </dev/null > "$(p "/tmp/cameshd-procd-dummy-$token.log")" 2>&1 &
    n=0
    until [ -f "$state/watch.ready" ] && watch_alive; do
        n=$((n+1)); [ "$n" -lt 30 ] || fail watcher_start_failed
        sleep .1
    done
    printf '%s\n' "$token" > "$active.new.$token"
    mv -f "$active.new.$token" "$active"
    sync
    echo armed
    ;;
 late-start)
    delay=${3:-}
    case "$delay" in 3|12) ;; *) fail bad_delay;; esac
    check_active
    exec 9>"$state/transition.lock"
    flock -x 9 || fail transition_lock_failed
    check_active
    [ ! -f "$state/disarming" ] && [ ! -f "$state/late.pending" ] || fail late_action_pending
    now=$(uptime)
    [ "$(( $(cat "$state/deadline") - now ))" -gt 20 ] || [ "${CAMESHD_DUMMY_TEST:-0}" = 1 ] || fail insufficient_guard_time
    [ -f "$trial_tmp/late-$delay.sh" ] && [ ! -L "$trial_tmp/late-$delay.sh" ] || fail late_script_missing
    [ "$(sha256sum "$trial_tmp/guard-exec" | awk '{print $1}')" = "$(cat "$state/helper.sha256")" ] || fail late_helper_drift
    : > "$state/late.pending"
    sync
    nohup "$trial_tmp/guard-exec" run "$state" "$trial_tmp/late-$delay.sh" "$((now + 20))" </dev/null > "$trial_tmp/late-$delay.log" 2>&1 &
    n=0
    until [ -f "$state/restart.group" ]; do
        n=$((n+1)); [ "$n" -lt 30 ] || fail late_owner_not_recorded
        sleep .1
    done
    echo late_started
    ;;
 late-clear)
    check_active
    exec 9>"$state/transition.lock"
    flock -x 9 || fail transition_lock_failed
    [ -f "$state/late.pending" ] && [ ! -f "$state/restart.group" ] || fail late_action_still_running
    rm -f "$state/late.pending"
    echo late_cleared
    ;;
 watch)
    [ -f "$state/ready" ] || fail state_missing
    [ ! -f "$state/watch.ready" ] || fail duplicate_watch
    printf '%s\n' "$$" > "$state/watch.pid"
    : > "$state/watch.ready"
    sync
    n=0
    while [ ! -f "$active" ]; do
        n=$((n+1)); [ "$n" -lt 50 ] || exit 0
        sleep .1
    done
    while [ -f "$active" ]; do
        if [ "$(bootid)" != "$(cat "$state/boot_id")" ] || [ "$(uptime)" -ge "$(cat "$state/deadline")" ]; then
            until sh "$0" cleanup "$token"; do sleep 1; done
            exit 0
        fi
        sleep 1
    done
    ;;
 cleanup|boot)
    check_active
    cleanup
    echo cleaned
    ;;
 status)
    check_active
    watch_alive
    printf 'service=%s\ndeadline=%s\nboot_id=%s\n' "$service" "$(cat "$state/deadline")" "$(cat "$state/boot_id")"
    ;;
 *) echo 'usage: guard preflight|arm|late-start|late-clear|watch|cleanup|boot|status 16-hex-token [60|3|12]' >&2; exit 2;;
esac

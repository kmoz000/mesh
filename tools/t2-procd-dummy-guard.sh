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
trial_tmp=$(p "/tmp/cameshd-procd-dummy-$token")
service="cameshd-procd-trial-$token"
state="$trial_tmp/state"
active="$trial_tmp/active"
guard_script="$trial_tmp/guard.sh"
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
    # QSDK BusyBox tr treats [:space:] as literal characters.
    value=$(list | tr -d ' \t\r\n') || return 1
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
        if [ -f "$state/restart.group" ]; then
            [ -x "$trial_tmp/guard-exec" ] && [ ! -L "$trial_tmp/guard-exec" ] &&
                [ "$(sha256sum "$trial_tmp/guard-exec" | awk '{print $1}')" = "$(cat "$state/helper.sha256")" ] || fail late_helper_drift
            "$trial_tmp/guard-exec" cancel "$state" || fail late_action_not_cancelled
        else
            [ -s "$state/late.pending" ] && [ -f "$state/restart.done" ] &&
                cmp -s "$state/late.pending" "$state/restart.done" || fail late_completion_unproven
        fi
        [ ! -f "$state/restart.group" ] || fail late_group_still_owned
        rm -f "$state/late.pending" "$state/restart.done"
    fi
    # This tool may delete only the name derived from its exact owner token.
    "$ubus" call service delete "{\"name\":\"$service\"}" >/dev/null 2>&1 || :
    absent || fail service_still_present
    [ -f "$guard_script" ] && [ ! -L "$guard_script" ] &&
        [ "$(sha256sum "$guard_script" | awk '{print $1}')" = "$(cat "$state/guard.sha256")" ] || fail guard_owner_drift
    rm -f "$active" "$state/watch.ready"
    sync
    [ ! -L "$trial_tmp" ] || fail trial_tmp_symlink
    rm -rf "$trial_tmp"
}
case "$action" in
 preflight)
    [ ! -e "$active" ] && [ ! -L "$active" ] && [ ! -e "$state" ] || fail another_trial_active
    [ -d "$trial_tmp" ] && [ ! -L "$trial_tmp" ] && [ -f "$guard_script" ] || fail stage_missing
    absent || fail service_preexists
    echo preflight_ok
    ;;
 arm)
    duration=${3:-}
    case "$duration" in ''|*[!0-9]*) fail bad_duration;; esac
    [ "$duration" -eq 60 ] || { [ "${CAMESHD_DUMMY_TEST:-0}" = 1 ] && [ "$duration" -ge 2 ]; } || fail bad_duration
    sh "$0" preflight "$token" >/dev/null
    [ -f "$trial_tmp/stage_start" ] || fail stage_start_missing
    stage_started=$(cat "$trial_tmp/stage_start")
    case "$stage_started" in ''|*[!0-9]*) fail stage_start_invalid;; esac
    [ "$(( $(uptime) - stage_started ))" -lt 110 ] || fail insufficient_stage_guard_time
    mkdir -m 0700 "$state"
    [ -f "$guard_script" ] && [ ! -L "$guard_script" ] || fail guard_missing
    sha256sum "$guard_script" | awk '{print $1}' > "$state/guard.sha256"
    [ -x "$trial_tmp/guard-exec" ] && [ ! -L "$trial_tmp/guard-exec" ] || fail helper_missing
    sha256sum "$trial_tmp/guard-exec" | awk '{print $1}' > "$state/helper.sha256"
    bootid > "$state/boot_id"
    now=$(uptime); printf '%s\n' "$((now + duration))" > "$state/deadline"
    : > "$state/ready"
    sync
    nohup sh "$0" watch "$token" </dev/null > "$trial_tmp/watch.log" 2>&1 &
    n=0
    until [ -f "$state/watch.ready" ] && watch_alive; do
        n=$((n+1)); [ "$n" -lt 30 ] || fail watcher_start_failed
        sleep 1
    done
    printf '%s\n' "$token" > "$active.new.$token"
    mv -f "$active.new.$token" "$active"
    sync
    echo armed
    ;;
 late-start)
    delay=${3:-}
    case "$delay" in 3|16) ;; *) fail bad_delay;; esac
    check_active
    exec 9>"$state/transition.lock"
    flock -x 9 || fail transition_lock_failed
    check_active
    [ ! -f "$state/disarming" ] && [ ! -f "$state/late.pending" ] || fail late_action_pending
    now=$(uptime)
    [ "$(( $(cat "$state/deadline") - now ))" -gt 20 ] || [ "${CAMESHD_DUMMY_TEST:-0}" = 1 ] || fail insufficient_guard_time
    [ -f "$trial_tmp/late-$delay.sh" ] && [ ! -L "$trial_tmp/late-$delay.sh" ] || fail late_script_missing
    [ "$(sha256sum "$trial_tmp/guard-exec" | awk '{print $1}')" = "$(cat "$state/helper.sha256")" ] || fail late_helper_drift
    watch_alive
    rm -f "$state/restart.done"
    : > "$state/late.pending"
    sync
    nohup "$trial_tmp/guard-exec" run "$state" "$trial_tmp/late-$delay.sh" "$((now + 20))" </dev/null > "$trial_tmp/late-$delay.log" 2>&1 &
    n=0
    until [ -f "$state/restart.group" ] || [ -f "$state/restart.done" ]; do
        n=$((n+1)); [ "$n" -lt 30 ] || fail late_owner_not_recorded
        sleep 1
    done
    if [ -f "$state/restart.group" ]; then
        # The helper can finish between this check and cp. Its receipt has
        # the same owner and is written before restart.group disappears.
        cp "$state/restart.group" "$state/late.pending" 2>/dev/null || {
            [ -f "$state/restart.done" ] || fail late_owner_lost
            cp "$state/restart.done" "$state/late.pending" || fail late_owner_lost
        }
    else
        cp "$state/restart.done" "$state/late.pending" || fail late_owner_lost
    fi
    [ -s "$state/late.pending" ] || fail late_owner_empty
    if [ -f "$state/restart.done" ]; then
        cmp -s "$state/late.pending" "$state/restart.done" || fail late_owner_receipt_mismatch
    fi
    echo late_started
    ;;
 late-clear)
    check_active
    exec 9>"$state/transition.lock"
    flock -x 9 || fail transition_lock_failed
    [ -s "$state/late.pending" ] && [ ! -f "$state/restart.group" ] &&
        [ -f "$state/restart.done" ] && cmp -s "$state/late.pending" "$state/restart.done" || fail late_action_still_running
    rm -f "$state/late.pending" "$state/restart.done"
    echo late_cleared
    ;;
 service-set|service-delete)
    check_active
    exec 9>"$state/transition.lock"
    flock -x 9 || fail transition_lock_failed
    check_active
    [ ! -f "$state/disarming" ] || fail trial_disarming
    [ "$(uptime)" -lt "$(cat "$state/deadline")" ] || fail trial_expired
    watch_alive
    if [ "$action" = service-set ]; then
        seconds=${3:-}
        case "$seconds" in 20|30) ;; *) fail bad_sleep_seconds;; esac
        "$ubus" call service set "{\"name\":\"$service\",\"instances\":{\"instance1\":{\"command\":[\"/bin/sleep\",\"$seconds\"]}}}" >/dev/null
        list
    else
        "$ubus" call service delete "{\"name\":\"$service\"}" >/dev/null
        absent || fail service_still_present
        echo deleted
    fi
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
        sleep 1
    done
    while [ -f "$active" ]; do
        if [ "$(bootid)" != "$(cat "$state/boot_id")" ] || [ "$(uptime)" -ge "$(cat "$state/deadline")" ]; then
            while [ -f "$active" ]; do
                sh "$0" cleanup "$token" && break
                sleep 1
            done
            exit 0
        fi
        sleep 1
    done
    ;;
 stage-watch)
    if [ -f "$active" ]; then
        while [ -f "$active" ]; do
            sh "$0" cleanup "$token" && break
            sleep 1
        done
    else
        [ ! -L "$trial_tmp" ] || fail trial_tmp_symlink
        rm -rf "$trial_tmp"
    fi
    ;;
 cleanup)
    check_active
    cleanup
    echo cleaned
    ;;
 status)
    check_active
    watch_alive
    printf 'service=%s\ndeadline=%s\nboot_id=%s\n' "$service" "$(cat "$state/deadline")" "$(cat "$state/boot_id")"
    ;;
 *) echo 'usage: guard preflight|arm|late-start|late-clear|service-set|service-delete|stage-watch|watch|cleanup|status 16-hex-token [60|3|16|20|30]' >&2; exit 2;;
esac

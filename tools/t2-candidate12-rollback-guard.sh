#!/bin/sh
# Router-local rollback for a staged daemon trial. Copy to the router first.
# The detached watch process survives loss of the initiating SSH shell.
set -eu
action=${1:-}
role=${2:-}
save_dir=${3:-}
case "$role" in root|relay) ;; *) echo 'role must be root or relay' >&2; exit 2 ;; esac
case "$save_dir" in /root/wmeshd-candidate12-*) ;; *) echo 'invalid save directory' >&2; exit 2 ;; esac
save_id=${save_dir#/root/wmeshd-candidate12-}
case "$save_id" in ''|*[!A-Za-z0-9_-]*) echo 'invalid save ID' >&2; exit 2 ;; esac

files='daemon:/usr/sbin/wmeshd config:/etc/config/wmesh service:/etc/init.d/wmeshd ap-service:/etc/init.d/wmeshd-root-ap ap-helper:/usr/libexec/wmeshd-root-ap'
hash_file() { sha256sum "$1" | awk '{print $1}'; }
each_file() {
    for entry in $files; do
        name=${entry%%:*}
        dest=${entry#*:}
        "$@" "$name" "$dest" || return 1
    done
}
save_one() {
    name=$1 dest=$2
    if [ -e "$dest" ]; then
        cp -p "$dest" "$save_dir/$name"
        hash_file "$save_dir/$name" > "$save_dir/$name.sha256"
    else
        : > "$save_dir/$name.absent"
    fi
}
verify_one() {
    name=$1
    if [ -f "$save_dir/$name.absent" ]; then return 0; fi
    [ -f "$save_dir/$name" ] && [ -f "$save_dir/$name.sha256" ] || return 1
    [ "$(hash_file "$save_dir/$name")" = "$(cat "$save_dir/$name.sha256")" ]
}
restore_one() {
    name=$1 dest=$2
    if [ -f "$save_dir/$name.absent" ]; then
        rm -f "$dest"
    else
        staged="$dest.wmeshd-rollback.$$"
        cp -p "$save_dir/$name" "$staged"
        mv -f "$staged" "$dest"
    fi
}
check_snapshot() {
    [ -f "$save_dir/snapshot.ready" ] && [ "$(cat "$save_dir/role")" = "$role" ] || {
        echo 'missing or mismatched rollback snapshot' >&2; exit 1;
    }
    each_file verify_one || { echo 'rollback snapshot hash mismatch' >&2; exit 1; }
}
acquire() {
    tries=0
    until mkdir "$save_dir/finalize.lock" 2>/dev/null; do
        [ -f "$save_dir/committed" ] && return 1
        [ -f "$save_dir/rolled-back" ] && return 1
        tries=$((tries + 1))
        [ "$tries" -lt 5 ] || { echo 'finalize lock busy' >&2; exit 1; }
        sleep 1
    done
}
clear_guard() {
    if [ "${WMESH_BOOT_ROLLBACK:-0}" != 1 ] && [ -f "$save_dir/guard.pid" ]; then
        guard_pid=$(cat "$save_dir/guard.pid")
        case "$guard_pid" in ''|*[!0-9]*) ;; *) [ "$guard_pid" = "$$" ] || kill "$guard_pid" 2>/dev/null || : ;; esac
    fi
    rm -f "$save_dir/guard.ready" "$save_dir/guard.pid"
    helper_dir=/tmp/wmeshd-candidate12-helper-$save_id
    if [ -d "$helper_dir" ] && [ ! -L "$helper_dir" ]; then
        rm -f "$helper_dir/daemon.gz"
        rmdir "$helper_dir" 2>/dev/null || :
    fi
}
disarm_boot() {
    active=/etc/wmeshd-candidate12-rollback.active
    [ -f "$active" ] || return 0
    [ "$(cat "$active")" = "$role $save_dir" ] || { echo 'active boot trial mismatch' >&2; return 1; }
    rm -f "$active"
    /etc/init.d/wmeshd-candidate12-rollback disable 2>/dev/null || :
    rm -f /etc/init.d/wmeshd-candidate12-rollback
}
case "$action" in
    snapshot)
        [ ! -e "$save_dir" ] || { echo 'snapshot directory exists' >&2; exit 1; }
        mkdir -m 0700 "$save_dir"
        printf '%s\n' "$role" > "$save_dir/role"
        each_file save_one
        if pidof wmeshd >/dev/null 2>&1; then : > "$save_dir/daemon.running"; fi
        # An AP activation trial may restart this separately managed service.
        # The activation script creates ap.restart-requested before touching it.
        if [ "$role" = root ] && [ -f /tmp/run/wmeshd-root-ap/owner ] &&
           ps | grep -q '[ /]usr/libexec/wmeshd-root-ap'; then
            : > "$save_dir/ap.running"
        fi
        : > "$save_dir/snapshot.ready"
        check_snapshot
        echo "snapshot_role=$role"
        ;;
    watch)
        delay=${4:-}
        case "$delay" in ''|*[!0-9]*) echo 'guard delay must be whole seconds' >&2; exit 2 ;; esac
        [ "$delay" -ge 2 ] || exit 2
        check_snapshot
        [ ! -f "$save_dir/guard.pid" ] || { echo 'guard already armed' >&2; exit 1; }
        printf '%s\n' "$$" > "$save_dir/guard.pid"
        trap 'rm -f "$save_dir/guard.ready" "$save_dir/guard.pid"' EXIT HUP INT TERM
        : > "$save_dir/guard.ready"
        sleep "$delay"
        [ ! -f "$save_dir/committed" ] || exit 0
        retry=0
        while :; do
            if sh "$0" rollback "$role" "$save_dir"; then
                exit 0
            fi
            retry=$((retry + 1))
            printf '%s\n' "$retry" > "$save_dir/rollback.retry-count"
            echo "rollback_retry=$retry delay_s=2" >&2
            sleep 2
        done
        ;;
    rollback)
        check_snapshot
        if ! acquire; then
            if [ -f "$save_dir/committed" ] || [ -f "$save_dir/rolled-back" ]; then exit 0; fi
            exit 1
        fi
        trap 'rmdir "$save_dir/finalize.lock" 2>/dev/null || :' EXIT
        [ ! -f "$save_dir/committed" ] || exit 0
        each_file restore_one
        if [ "${WMESH_BOOT_ROLLBACK:-0}" != 1 ] && [ -f "$save_dir/ap.restart-requested" ]; then
            if [ -f "$save_dir/ap.running" ]; then
                /etc/init.d/wmeshd-root-ap restart || {
                    echo 'restored AP files but AP restart failed' >&2; exit 1;
                }
                ap_wait=0
                until [ -f /tmp/run/wmeshd-root-ap/owner ] &&
                      ps | grep -q '[h]ostapd /tmp/run/wmeshd-root-ap/hostapd.conf' &&
                      brctl show br-lan | grep -q wmbh0; do
                    ap_wait=$((ap_wait + 1))
                    [ "$ap_wait" -lt 30 ] || {
                        echo 'restored AP files but primary AP did not recover' >&2; exit 1;
                    }
                    sleep 1
                done
            else
                [ ! -x /etc/init.d/wmeshd-root-ap ] || /etc/init.d/wmeshd-root-ap stop || :
            fi
        fi
        if [ "${WMESH_BOOT_ROLLBACK:-0}" != 1 ]; then
            if [ -f "$save_dir/daemon.absent" ]; then
                [ ! -x /etc/init.d/wmeshd ] || /etc/init.d/wmeshd stop || :
            elif [ -f "$save_dir/daemon.running" ]; then
                /etc/init.d/wmeshd restart || { echo 'restored files but daemon restart failed' >&2; exit 1; }
            else
                [ ! -x /etc/init.d/wmeshd ] || /etc/init.d/wmeshd stop || :
            fi
        fi
        : > "$save_dir/rolled-back"
        clear_guard
        disarm_boot
        sync
        echo "rollback_role=$role"
        ;;
    commit)
        check_snapshot
        [ -f "$save_dir/guard.ready" ] || { echo 'guard is not armed' >&2; exit 1; }
        acquire || { echo 'trial already finalized' >&2; exit 1; }
        trap 'rmdir "$save_dir/finalize.lock" 2>/dev/null || :' EXIT
        [ ! -f "$save_dir/rolled-back" ] || exit 1
        : > "$save_dir/committed"
        sync
        clear_guard
        disarm_boot
        sync
        echo "committed_role=$role"
        ;;
    boot)
        check_snapshot
        if [ -f "$save_dir/committed" ] || [ -f "$save_dir/rolled-back" ]; then
            disarm_boot
            exit 0
        fi
        WMESH_BOOT_ROLLBACK=1 sh "$0" rollback "$role" "$save_dir"
        : > "$save_dir/boot-restored"
        ;;
    *) echo 'usage: guard snapshot|watch|rollback|commit root|relay /root/wmeshd-candidate12-ID [seconds]' >&2; exit 2 ;;
esac

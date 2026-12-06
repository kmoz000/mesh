#!/bin/sh
# SOURCE ONLY. One-shot matched-service path guard; never enable at boot.
set -eu
set +x
umask 077

action=${1:-}
role=${2:-}
case "$role" in root|relay) :;; *) echo matched_service_error=role >&2; exit 1;; esac
trial=${3:-}
[ "${#trial}" -eq 32 ] || { echo matched_service_error=trial >&2; exit 1; }
case "$trial" in *[!0-9a-f]*) echo matched_service_error=trial >&2; exit 1;; esac
stage=/tmp/wmesh-matched-service-v1-$role-$trial
state=/tmp/run/wmesh-matched-service-v1-$role-$trial
service=wmesh-matched-service-v1-$role-$trial-watch
helper=$stage/t2-matched-service-udp
rtt_helper=$stage/t2-matched-service-icmp-rtt
preopen_helper=$stage/t2-matched-rtt-preopen-vm
lockfd_helper=$stage/t2-matched-rtt-lockfd
target_publisher=$stage/t2-matched-rtt-target-publish
init=$stage/$service
# VM-compiled ARM64 is pinned here; live stage still requires separate ABI,
# guard-fault, health and RTT review. This script is source-only.
expected_sha=ebbd495c67080febbd9e56ff071dc2068165dd6060b02f29a72f19326206069b
expected_rtt_sha=f10863d0e3d9abd24e4124c3fc59328aec795627d0c582f6294a562b624c8f3b
boot=$(cat /proc/sys/kernel/random/boot_id) || exit 1

fail() { vm_fail_reason=$1; echo "matched_service_error=$1" >&2; exit 1; }
num() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
hex32() {
    [ "${#1}" -eq 32 ] || return 1
    case "$1" in *[!0-9a-f]*) return 1;; esac
    return 0
}
mono() {
    v=$(awk '{split($1,a,".");print a[1]}' /proc/uptime 9>&-) || return 1
    num "$v" && echo "$v"
}
mono_ns() {
    awk '{printf "%.0f\n", $1 * 1000000000}' /proc/uptime 9>&-
}
active_bands() {
    if [ "$role" = root ]; then echo 'rtt 0'; return; fi
    case "$(cat "$state/arm" 9>&-)" in
        A) echo 6;; B) echo 5;; C) echo '6 5';; *) return 1;;
    esac
}
file_owned() {
    [ -f "$1" ] && [ ! -L "$1" ] &&
    [ "$(stat -c '%u:%a' "$1" 9>&-)" = "0:$2" ]
}
grouped_once() {
    path=$1; line=$2
    [ ! -e "$path" ] && [ ! -L "$path" ] || return 1
    temp=$path.$$
    [ ! -e "$temp" ] && [ ! -L "$temp" ] || return 1
    printf '%s\n' "$line" > "$temp" || return 1
    file_owned "$temp" 600 && [ "$(stat -c '%h' "$temp" 9>&-)" = 1 ] || return 1
    ln "$temp" "$path" 9>&- || return 1
    rm -f "$temp" 9>&- || return 1
    file_owned "$path" 600 && [ "$(stat -c '%h' "$path" 9>&-)" = 1 ] &&
        [ "$(cat "$path" 9>&-)" = "$line" ]
}
grouped_remaining() {
    deadline=$(cat "$state/deadline" 9>&-) || return 1
    num "$deadline" || return 1
    now=$(mono) || return 1
    [ "$((deadline-now))" -ge "$1" ]
}
published_target() {
    [ "$role" = root ] && file_owned "$state/launch.target" 600 &&
        file_owned "$state/publish.done" 600 &&
        [ "$(stat -c '%h' "$state/launch.target" 9>&-)" = 1 ] &&
        [ "$(stat -c '%h' "$state/publish.done" 9>&-)" = 1 ] || return 1
    read -r tb tn ta ti tv < "$state/launch.target" || return 1
    read -r db dn dd di dt < "$state/publish.done" || return 1
    [ "$tb" = "$boot" ] && [ "$tn" = "$trial" ] &&
        [ "$ta" = "$(cat "$state/arm" 9>&-)" ] &&
        [ "$ti" = "$(cat "$state/ifindex.6" 9>&-)" ] && num "$tv" &&
        [ "$(cat "$state/launch.target" 9>&-)" = "$tb $tn $ta $ti $tv" ] &&
        [ "$db" = "$boot" ] && [ "$dn" = "$trial" ] &&
        [ "$(stat -c '%d:%i' "$state/launch.target" 9>&-)" = "$dd:$di" ] &&
        [ "$dt" = "$tv" ] &&
        [ "$(cat "$state/publish.done" 9>&-)" = "$db $dn $dd $di $dt" ] ||
        return 1
    for temp in "$state"/launch.target.tmp.*; do
        [ ! -e "$temp" ] && [ ! -L "$temp" ] || return 1
    done
    printf '%s\n' "$tv"
}
grouped_txn_live() {
    file_owned "$state/transact.owner" 600 &&
        [ "$(stat -c '%h' "$state/transact.owner" 9>&-)" = 1 ] || return 1
    read -r ob on orole op os < "$state/transact.owner" || return 1
    [ "$ob" = "$boot" ] && [ "$on" = "$trial" ] &&
        [ "$orole" = "$role" ] && num "$op" && num "$os" &&
        [ "$(cat "$state/transact.owner" 9>&-)" = "$ob $on $orole $op $os" ] ||
        return 1
    pair=$(proc_pair "$op") || return 1
    read -r code start <<EOF
$pair
EOF
    case "$code" in R|S) :;; *) return 1;; esac
    [ "$start" = "$os" ] && kill -0 "$op" 2>/dev/null
}
lock_take() {
    if [ "$role" = root ]; then
        [ "${T2_PREOPEN_LOCKFD9:-}" = 1 ] || return 1
        file_owned "$state/tx.lock.identity" 600 &&
            [ "$(stat -c '%h' "$state/tx.lock.identity" 9>&-)" = 1 ] || return 1
        read -r lb ln sd si ld li < "$state/tx.lock.identity" || return 1
        [ "$lb" = "$boot" ] && [ "$ln" = "$trial" ] &&
            [ "$(stat -c '%d:%i' "$state" 9>&-)" = "$sd:$si" ] &&
            [ "$(stat -c '%d:%i' "$state/tx.lock" 9>&-)" = "$ld:$li" ] &&
            [ "$(stat -L -c '%d:%i' /proc/self/fd/9)" = "$ld:$li" ] ||
            return 1
    else
        [ ! -L "$state/tx.lock" ] || return 1
        exec 9> "$state/tx.lock" || return 1
    fi
    i=0
    until flock -n 9; do
        i=$((i+1)); [ "$i" -le 3 ] || return 1
        sleep 1
    done
}
lock_drop() {
    flock -u 9 || return 1
    [ "$role" = root ] || exec 9>&-
}
ledger_scan() {
    generation=0; last_watcher=
    for entry in "$state"/watch.gen.*; do
        [ -e "$entry" ] || [ -L "$entry" ] || continue
        generation=$((generation+1))
        sequence=$(printf '%06d' "$generation") || return 1
        [ "$entry" = "$state/watch.gen.$sequence" ] &&
            [ -f "$entry" ] && [ ! -L "$entry" ] &&
            [ "$(stat -c '%u:%a:%h' "$entry" 9>&-)" = 0:600:1 ] || return 1
        IFS= read -r line < "$entry" || return 1
        [ "$(wc -l < "$entry" 9>&-)" -eq 1 ] &&
            [ "$(wc -c < "$entry" 9>&-)" -eq "$((${#line}+1))" ] || return 1
        set -- $line
        [ "$#" -eq 5 ] && [ "$1" = "$boot" ] &&
            [ "$2" = "$(cat "$state/nonce" 9>&-)" ] &&
            [ "$3" = "$sequence" ] && num "$4" && num "$5" &&
            [ "$line" = "$1 $2 $3 $4 $5" ] || return 1
        if [ "$generation" -eq 1 ]; then
            [ ! -e "$state/watch.initial" ] ||
                [ "$(cat "$state/watch.initial" 9>&-)" = "$1 $2 $4 $5" ] || return 1
        else
            exact_gone "$previous_pid" "$previous_start" || return 1
        fi
        previous_pid=$4; previous_start=$5
        last_watcher="$1 $2 $4 $5"
    done
}
ledger_ready() {
    ledger_scan && [ "$generation" -gt 0 ] &&
        file_owned "$state/watch.ready" 600 &&
        [ "$(cat "$state/watch.ready" 9>&-)" = "$last_watcher" ]
}
ledger_register() {
    lock_take || return 1
    if [ -e "$state/watch.freeze" ] || [ -L "$state/watch.freeze" ]; then
        if [ ! -e "$state/watch.frozen-respawn" ] &&
           [ ! -L "$state/watch.frozen-respawn" ]; then
            grouped_once "$state/watch.frozen-respawn" \
                "$boot $(cat "$state/nonce" 9>&-) $$ $1" || :
        fi
        : > "$state/quarantine"
        lock_drop; return 1
    fi
    if [ -e "$state/stop.request" ] ||
       [ -e "$state/disarmed" ] || ! ledger_scan; then
        lock_drop; return 1
    fi
    if [ "$generation" -gt 0 ]; then
        exact_gone "$previous_pid" "$previous_start" || { lock_drop; return 1; }
    else
        [ ! -e "$state/watch.initial" ] && [ ! -L "$state/watch.initial" ] || {
            lock_drop; return 1;
        }
    fi
    [ ! -L "$state/watch.ready" ] || { lock_drop; return 1; }
    [ ! -e "$state/watch.ready" ] || file_owned "$state/watch.ready" 600 || {
        lock_drop; return 1;
    }
    generation=$((generation+1))
    [ "$generation" -le 999999 ] || { lock_drop; return 1; }
    sequence=$(printf '%06d' "$generation") || { lock_drop; return 1; }
    entry=$state/watch.gen.$sequence
    [ ! -e "$entry" ] && [ ! -L "$entry" ] || { lock_drop; return 1; }
    # The exclusive create is the durable same-boot commit. An interrupted
    # write leaves a malformed entry and prevents a later watcher launching.
    ( set -C; printf '%s %s %s %s %s\n' "$boot" "$(cat "$state/nonce" 9>&-)" \
        "$sequence" "$$" "$1" > "$entry" ) || { lock_drop; return 1; }
    ledger_scan && [ "$last_watcher" = "$boot $(cat "$state/nonce" 9>&-) $$ $1" ] || {
        lock_drop; return 1;
    }
    if [ "$generation" -eq 1 ]; then
        printf '%s\n' "$last_watcher" > "$state/watch.initial" || { lock_drop; return 1; }
    fi
    printf '%s\n' "$last_watcher" > "$state/watch.ready" || { lock_drop; return 1; }
    lock_drop
}
admission_lock() {
    path=/tmp/run/wmesh-matched-service-v1-$role-admission.lock
    [ ! -L "$path" ] || return 1
    exec 7> "$path" || return 1
    [ "$(stat -c '%u:%a' "$path")" = 0:600 ] || return 1
    i=0
    until flock -n 7; do
        i=$((i+1)); [ "$i" -le 2 ] || return 1
        sleep 1
    done
}
admission_drop() { exec 7>&-; }
vm_only() {
    vm=/tmp/wmesh-disposable-vm-authorized
    [ -f "$vm" ] && [ ! -L "$vm" ] &&
    [ "$(stat -c '%u:%a' "$vm")" = 0:600 ] &&
    [ "$(cat "$vm")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] &&
    { cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null |
      tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; }
}
vm_watch_exit() {
    vm_exit_rc=$1
    if [ -d "$state" ] && [ ! -L "$state" ]; then
        vm_pair=$(proc_pair "$$" 9>&- 2>/dev/null || printf unknown)
        vm_clock=$(mono_ns 9>&- 2>/dev/null || printf unknown)
        vm_path=$state/vm.watch.exit.$$
        if [ ! -e "$vm_path" ] && [ ! -L "$vm_path" ]; then
            printf '%s %s %s %s %s rc=%s reason=%s\n' \
                "$boot" "$trial" "$$" "$vm_pair" "$vm_clock" \
                "$vm_exit_rc" "${vm_fail_reason:-unknown}" \
                > "$vm_path" 9>&- 2>/dev/null || :
        fi
    fi
    return 0
}
vm_rtt_poll() {
    # VM-only bounded diagnostic after a failed readiness check. Never changes
    # the two-poll admission limit or creates a production receipt.
    vm_only || return 0
    diag_now=$(mono_ns) || diag_now=unreadable
    diag_remaining=unreadable
    if num "$diag_now" && num "$target"; then
        diag_remaining=$((target-diag_now))
    fi
    diag_owner=absent; diag_proc=absent; diag_live=0
    if [ -e "$state/child.rtt.owner" ] || [ -L "$state/child.rtt.owner" ]; then
        diag_owner=$(cat "$state/child.rtt.owner" 9>&-) || diag_owner=unreadable
        if receipt rtt; then
            diag_proc=$(proc_pair "$cp") || diag_proc=unreadable
            if alive "$cp" "$cs"; then diag_live=1; fi
        else
            diag_proc=invalid_receipt
        fi
    fi
    diag_bytes=absent; diag_header=absent
    if [ -e "$state/flow.rtt.csv" ] || [ -L "$state/flow.rtt.csv" ]; then
        diag_bytes=$(stat -c '%s' "$state/flow.rtt.csv" 9>&-) || diag_bytes=unreadable
        if grep -qx "# ready=1 arm=$arm epochs=600 rate_pps=20 payload_bytes=64 ifindex=$rootif load_start_mono_ns=$target" "$state/flow.rtt.csv"; then
            diag_header=exact
        else
            diag_rc=$?
            if [ "$diag_rc" -eq 1 ]; then diag_header=absent; else diag_header=unreadable; fi
        fi
    fi
    diag_exit=absent
    if [ -e "$state/exit.rtt.status" ] || [ -L "$state/exit.rtt.status" ]; then
        diag_exit=$(cat "$state/exit.rtt.status" 9>&-) || diag_exit=unreadable
    fi
    printf 'poll=%s mono_ns=%s target_remaining_ns=%s owner=%s proc=%s live=%s bytes=%s exact_header=%s exit=%s\n' \
        "$1" "$diag_now" "$diag_remaining" "$diag_owner" "$diag_proc" "$diag_live" "$diag_bytes" "$diag_header" "$diag_exit" >> "$state/vm.rtt.poll" || :
}
proc_pair() {
    num "$1" && [ -r "/proc/$1/stat" ] || return 1
    line=$(cat "/proc/$1/stat" 9>&-) || return 1
    case "$line" in "$1 "*') '*) :;; *) return 1;; esac
    tail=${line##*) }
    set -- $tail
    [ "$#" -ge 20 ] || return 1
    code=$1
    shift 19
    num "$1" && printf '%s %s\n' "$code" "$1"
}
exact_gone() {
    num "$1" && num "$2" || return 1
    [ -e "/proc/$1" ] || return 0
    pair=$(proc_pair "$1") || return 1
    read -r code start <<EOF
$pair
EOF
    [ "$start" != "$2" ] || [ "$code" = Z ] || [ "$code" = X ]
}
alive() {
    exact_gone "$1" "$2" && return 1
    pair=$(proc_pair "$1") || return 1
    read -r code start <<EOF
$pair
EOF
    [ "$start" = "$2" ] && [ "$code" != Z ] && [ "$code" != X ] &&
        kill -0 "$1" 2>/dev/null
}
prior_idle() {
    for prior in /tmp/run/wmesh-matched-service-v1-$role-*; do
        [ -e "$prior" ] || continue
        [ "$prior" != "$state" ] || continue
        case "$prior" in *-admission.lock) continue;; esac
        [ -d "$prior" ] && [ ! -L "$prior" ] &&
            [ "$(stat -c '%u:%a' "$prior")" = 0:700 ] &&
            [ -f "$prior/disarmed" ] && [ -f "$prior/stopped" ] &&
            file_owned "$prior/watch.freeze" 600 &&
            [ ! -e "$prior/active" ] && [ ! -L "$prior/active" ] &&
            [ ! -e "$prior/quarantine" ] && [ ! -L "$prior/quarantine" ] &&
            [ -f "$prior/storage.prune.done" ] &&
            [ ! -L "$prior/storage.prune.done" ] &&
            [ "$(stat -c '%u:%a:%h' "$prior/storage.prune.done")" = 0:600:1 ] &&
            [ "$(cat "$prior/boot")" = "$boot" ] || return 1
        previous=${prior##*/wmesh-matched-service-v1-$role-}
        [ "${#previous}" -eq 32 ] || return 1
        case "$previous" in *[!0-9a-f]*) return 1;; esac
        original_state=$state; state=$prior
        ledger_scan && [ "$generation" -gt 0 ] || { state=$original_state; return 1; }
        for entry in "$prior"/watch.gen.*; do
            read -r eb en es ep et < "$entry" || { state=$original_state; return 1; }
            exact_gone "$ep" "$et" || { state=$original_state; return 1; }
        done
        file_owned "$prior/active.remove.intent" 600 &&
            file_owned "$prior/active.remove.done" 600 &&
            remove_owner && exact_gone "$remove_pid" "$remove_start" &&
            [ "$(cat "$prior/active.remove.done")" = "$boot $previous $remove_pid $remove_start" ] || {
                state=$original_state; return 1;
            }
        state=$original_state
        [ "$(ubus -S call service list "{\"name\":\"wmesh-matched-service-v1-$role-$previous-watch\"}")" = '{}' ] || return 1
        for prior_receipt in "$prior"/watch.ready; do
            [ -f "$prior_receipt" ] && [ ! -L "$prior_receipt" ] || return 1
            read -r rb rn rp rs < "$prior_receipt" || return 1
            [ "$rb" = "$boot" ] && [ "$rn" = "$previous" ] &&
                exact_gone "$rp" "$rs" || return 1
        done
        for intent in "$prior"/launch.*.intent; do
            [ -e "$intent" ] || continue
            child=${intent##*/launch.}; child=${child%.intent}
            prior_receipt=$prior/child.$child.owner
            [ -f "$prior_receipt" ] && [ ! -L "$prior_receipt" ] || return 1
            read -r rb rn rp rs < "$prior_receipt" || return 1
            [ "$rb" = "$boot" ] && [ "$rn" = "$previous" ] &&
                exact_gone "$rp" "$rs" || return 1
        done
    done
}
owned() {
    [ -d "$state" ] && [ ! -L "$state" ] &&
    [ "$(stat -c '%u:%a' "$state")" = 0:700 ] &&
    file_owned "$state/boot" 600 &&
    [ "$(cat "$state/boot")" = "$boot" ] &&
    file_owned "$state/role" 600 &&
    [ "$(cat "$state/role")" = "$role" ] &&
    file_owned "$state/nonce" 600 &&
    hex32 "$(cat "$state/nonce")" &&
    file_owned "$state/arm" 600 &&
    case "$(cat "$state/arm")" in A|B|C) true;; *) false;; esac &&
    file_owned "$state/interval" 600 &&
    num "$(cat "$state/interval")" &&
    file_owned "$state/epochs" 600 &&
    num "$(cat "$state/epochs")" || fail state_identity
}
binary_ok() {
    file_owned "$helper" 755 || return 1
    sum=$(sha256sum "$helper") || return 1
    [ "${sum%% *}" = "$expected_sha" ] || return 1
    [ "$role" != root ] || {
        file_owned "$rtt_helper" 755 &&
        sum=$(sha256sum "$rtt_helper") &&
        [ "${sum%% *}" = "$expected_rtt_sha" ]
    }
}
receipt() {
    band=$1
    file_owned "$state/child.$band.owner" 600 || return 1
    read -r cb cn cp cs < "$state/child.$band.owner" || return 1
    [ "$cb" = "$boot" ] && [ "$cn" = "$(cat "$state/nonce")" ] &&
        num "$cp" && num "$cs"
}
preopen_ready() (
    receipt rtt && alive "$cp" "$cs" &&
        file_owned "$state/socket.ready" 600 &&
        [ "$(stat -c '%h' "$state/socket.ready" 9>&-)" = 1 ] &&
        [ "$(cat "$state/socket.ready" 9>&-)" = "$boot $trial $cp $cs $(cat "$state/ifindex.6" 9>&-)" ]
)
child_gone() {
    band=$1
    receipt "$band" || return 1
    exact_gone "$cp" "$cs"
}
intent_namespace_ok() {
    bands=$(active_bands) || return 1
    nonce=$(cat "$state/nonce" 9>&-) || return 1
    for entry in "$state"/launch.*.intent "$state"/child.*.owner \
                 "$state"/child.*.approved "$state"/exit.*.status; do
        [ -e "$entry" ] || [ -L "$entry" ] || continue
        name=${entry##*/}
        allowed=0
        for band in $bands; do
            case "$name" in
                "launch.$band.intent"|"child.$band.owner"|\
                "child.$band.approved"|"exit.$band.status") allowed=1;;
            esac
        done
        [ "$allowed" -eq 1 ] || return 1
        if [ "${name#launch.}" != "$name" ]; then
            band=${name#launch.}; band=${band%.intent}
            file_owned "$entry" 600 &&
                [ "$(stat -c '%h' "$entry" 9>&-)" = 1 ] &&
                [ "$(wc -l < "$entry" 9>&-)" -eq 1 ] &&
                [ "$(cat "$entry" 9>&-)" = "$boot $nonce $band" ] || return 1
        else
            case "$name" in
                child.*) band=${name#child.}; band=${band%%.*};;
                exit.*) band=${name#exit.}; band=${band%.status};;
                *) return 1;;
            esac
            file_owned "$entry" 600 &&
                [ "$(stat -c '%h' "$entry" 9>&-)" = 1 ] || return 1
            [ -e "$state/launch.$band.intent" ] &&
                [ ! -L "$state/launch.$band.intent" ] || return 1
        fi
    done
}
children_gone() {
    intent_namespace_ok || return 1
    for band in $(active_bands); do
        [ -e "$state/launch.$band.intent" ] ||
            [ -L "$state/launch.$band.intent" ] || continue
        child_gone "$band" || return 1
    done
}
terminal_child_zero() {
    for band in $(active_bands); do
        file_owned "$state/launch.$band.intent" 600 &&
            file_owned "$state/child.$band.owner" 600 &&
            file_owned "$state/child.$band.approved" 600 &&
            file_owned "$state/exit.$band.status" 600 &&
            receipt "$band" && exact_gone "$cp" "$cs" &&
            [ "$(stat -c '%h' "$state/child.$band.owner" 9>&-)" = 1 ] &&
            [ "$(stat -c '%h' "$state/child.$band.approved" 9>&-)" = 1 ] &&
            [ "$(stat -c '%h' "$state/exit.$band.status" 9>&-)" = 1 ] &&
            [ "$(cat "$state/child.$band.owner" 9>&-)" =
              "$boot $(cat "$state/nonce" 9>&-) $cp $cs" ] &&
            [ "$(cat "$state/child.$band.approved" 9>&-)" =
              "$boot $(cat "$state/nonce" 9>&-) $cp $cs" ] &&
            [ "$(cat "$state/exit.$band.status" 9>&-)" = 0 ] || return 1
    done
    for entry in "$state"/launch.*.intent "$state"/child.*.owner \
                 "$state"/child.*.approved "$state"/exit.*.status; do
        [ -e "$entry" ] || [ -L "$entry" ] || continue
        name=${entry##*/}
        arm=$(cat "$state/arm" 9>&-) || return 1
        case "$role:$arm:$name" in
            root:*:launch.rtt.intent|root:*:launch.0.intent|\
            root:*:child.rtt.owner|root:*:child.0.owner|\
            root:*:child.rtt.approved|root:*:child.0.approved|\
            root:*:exit.rtt.status|root:*:exit.0.status|\
            relay:A:launch.6.intent|relay:A:child.6.owner|\
            relay:A:child.6.approved|relay:A:exit.6.status|\
            relay:B:launch.5.intent|relay:B:child.5.owner|\
            relay:B:child.5.approved|relay:B:exit.5.status|\
            relay:C:launch.5.intent|relay:C:launch.6.intent|\
            relay:C:child.5.owner|relay:C:child.6.owner|\
            relay:C:child.5.approved|relay:C:child.6.approved|\
            relay:C:exit.5.status|relay:C:exit.6.status) :;;
            *) return 1;;
        esac
    done
}
record_exit() {
    band=$1
    receipt "$band" || return 1
    if [ -e "$state/exit.$band.status" ] ||
       [ -L "$state/exit.$band.status" ]; then
        file_owned "$state/exit.$band.status" 600 &&
        [ "$(stat -c '%h' "$state/exit.$band.status" 9>&-)" = 1 ] &&
        num "$(cat "$state/exit.$band.status")"
        return
    fi
    if wait "$cp" 2>/dev/null; then rc=0; else rc=$?; fi
    num "$rc" || return 1
    grouped_once "$state/exit.$band.status" "$rc" || return 1
}
stop_children() {
    unresolved=0
    intent_namespace_ok || unresolved=1
    for band in $(active_bands); do
        [ -e "$state/launch.$band.intent" ] ||
            [ -L "$state/launch.$band.intent" ] ||
            [ -e "$state/child.$band.owner" ] ||
            [ -L "$state/child.$band.owner" ] || continue
        if ! receipt "$band"; then unresolved=1; continue; fi
        if child_gone "$band"; then
            record_exit "$band" || unresolved=1
            continue
        fi
        pair=$(proc_pair "$cp") || { unresolved=1; continue; }
        read -r code start <<EOF
$pair
EOF
        [ "$start" = "$cs" ] || { unresolved=1; continue; }
        kill -TERM "$cp" 2>/dev/null || :
        sleep 1
        if alive "$cp" "$cs"; then kill -KILL "$cp" 2>/dev/null || :; fi
        sleep 1
        if ! child_gone "$band"; then unresolved=1; continue; fi
        record_exit "$band" || unresolved=1
    done
    [ "$unresolved" -eq 0 ] && children_gone
}
remove_owner() {
    file_owned "$state/active.remove.owner" 600 || return 1
    read -r rb rn remove_pid remove_start < "$state/active.remove.owner" || return 1
    [ "$rb" = "$boot" ] && [ "$rn" = "$(cat "$state/nonce")" ] &&
        num "$remove_pid" && num "$remove_start" &&
        [ "$(cat "$state/active.remove.owner")" = "$rb $rn $remove_pid $remove_start" ]
}
bounded_active_remove() {
    [ ! -L "$state/active" ] && [ ! -L "$state/active.remove.intent" ] &&
        [ ! -L "$state/active.remove.owner" ] &&
        [ ! -L "$state/active.remove.done" ] || return 1
    if [ -e "$state/active.remove.done" ]; then
        remove_owner && exact_gone "$remove_pid" "$remove_start" &&
            [ ! -e "$state/active" ] || return 1
        return 0
    fi
    if [ -e "$state/active.remove.intent" ]; then
        file_owned "$state/active.remove.intent" 600 &&
            [ "$(cat "$state/active.remove.intent")" = "$boot $(cat "$state/nonce")" ] &&
            remove_owner || return 1
    else
        [ -e "$state/active" ] && file_owned "$state/active" 600 &&
            [ ! -e "$state/active.remove.owner" ] || return 1
        printf '%s %s\n' "$boot" "$(cat "$state/nonce")" > "$state/active.remove.intent" || return 1
        sh -c '
            state=$1; boot=$2; nonce=$3
            p=$$; line=$(cat "/proc/$p/stat") || exit 2
            tail=${line##*) }; set -- $tail
            [ "$#" -ge 20 ] || exit 2
            start=${20}
            case "$start" in ""|*[!0-9]*) exit 2;; esac
            printf "%s %s %s %s\n" "$boot" "$nonce" "$p" "$start" > "$state/active.remove.owner" || exit 2
            exec /bin/rm "$state/active"
        ' _ "$state" "$boot" "$(cat "$state/nonce")" &
        spawned=$!
        i=0
        until remove_owner; do
            i=$((i+1)); [ "$i" -le 3 ] || return 1
            sleep 1
        done
        [ "$remove_pid" = "$spawned" ] || return 1
    fi
    i=0
    until exact_gone "$remove_pid" "$remove_start"; do
        i=$((i+1)); [ "$i" -le 3 ] || break
        sleep 1
    done
    if ! exact_gone "$remove_pid" "$remove_start"; then
        pair=$(proc_pair "$remove_pid") || return 1
        read -r code current_start <<EOF
$pair
EOF
        [ "$current_start" = "$remove_start" ] || return 1
        kill -TERM "$remove_pid" 2>/dev/null || :
        sleep 1
    fi
    if ! exact_gone "$remove_pid" "$remove_start"; then
        pair=$(proc_pair "$remove_pid") || return 1
        read -r code current_start <<EOF
$pair
EOF
        [ "$current_start" = "$remove_start" ] || return 1
        kill -KILL "$remove_pid" 2>/dev/null || :
        sleep 1
    fi
    exact_gone "$remove_pid" "$remove_start" &&
        [ ! -e "$state/active" ] && [ ! -L "$state/active" ] || return 1
    printf '%s %s %s %s\n' "$boot" "$(cat "$state/nonce")" \
        "$remove_pid" "$remove_start" > "$state/active.remove.done" || return 1
}
finish() {
    owned
    if ! stop_children; then
        if [ ! -e "$state/quarantine" ] && [ ! -L "$state/quarantine" ]; then
            : > "$state/quarantine" || :
        fi
        return 1
    fi
    [ ! -L "$state/quarantine" ] || return 1
    if [ -e "$state/quarantine" ]; then
        file_owned "$state/quarantine" 600 &&
            [ "$(stat -c '%h' "$state/quarantine" 9>&-)" = 1 ] || return 1
        rm -f "$state/quarantine" || return 1
    fi
    bounded_active_remove || return 1
    [ ! -e "$state/stopped" ] && [ ! -L "$state/stopped" ] || return 1
    : > "$state/stopped"
}
identity_ok() {
    for band in 5 6; do
        if [ "$role" = root ]; then
            dev=br-lan
            ipaddr=10.99.99.1
            [ "$band" = 6 ] && ipaddr=10.98.99.1
        else
            dev=wmbhsta1
            ipaddr=10.99.99.2
            [ "$band" = 6 ] && { dev=wmbhsta0; ipaddr=10.98.99.2; }
            [ ! -e "/sys/class/net/$dev/master" ] || return 1
        fi
        idx=$(cat "/sys/class/net/$dev/ifindex") || return 1
        [ "$idx" = "$(cat "$state/ifindex.$band")" ] || return 1
        addr=$(ip -4 -o addr show dev "$dev") || return 1
        printf '%s\n' "$addr" | grep -q " inet $ipaddr/30 " || return 1
    done
}
watch_registered() {
    ledger_ready || return 1
    listing=$(ubus -S call service list "{\"name\":\"$service\"}") || return 1
    running=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.running") || return 1
    pid=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.pid") || return 1
    cmd0=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[0]") || return 1
    cmd1=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[1]") || return 1
    cmd2=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[2]") || return 1
    cmd3=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[3]") || return 1
    read -r rb rn rp rs < "$state/watch.ready" || return 1
    [ "$rb" = "$boot" ] && [ "$rn" = "$(cat "$state/nonce")" ] &&
    [ "$running" = true ] && [ "$pid" = "$rp" ] || return 1
    if [ "$role" = root ]; then
        [ "$cmd0" = "$lockfd_helper" ] && [ "$cmd1" = exec ] &&
            [ "$cmd2" = "$trial" ] && [ "$cmd3" = watch ] || return 1
    else
        cmd4=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[4]") || return 1
        [ "$cmd0" = /bin/sh ] && [ "$cmd1" = "$stage/guard.sh" ] &&
            [ "$cmd2" = watch ] && [ "$cmd3" = "$role" ] &&
            [ "$cmd4" = "$trial" ] || return 1
    fi
    alive "$rp" "$rs"
}
vm_child_launch_diag() {
    vm_only && [ "$role" = root ] && [ "$band" = 0 ] || return 0
    [ ! -L "$state/vm.child.0.bracket" ] || return 0
    printf 'phase=%s mono_ns=%s pid=%s\n' "$1" \
        "$(mono_ns 9>&- 2>/dev/null || printf unknown)" "$$" \
        >> "$state/vm.child.0.bracket" 9>&- 2>/dev/null || :
}
child_launch() {
    band=$1
    vm_child_launch_diag before_lock
    lock_take || return 1
    vm_child_launch_diag lock_acquired
    if [ -e "$state/launch.$band.intent" ] ||
       [ -L "$state/launch.$band.intent" ] ||
       [ -e "$state/child.$band.approved" ] ||
       [ -L "$state/child.$band.approved" ] ||
       [ -e "$state/watch.freeze" ] || [ -L "$state/watch.freeze" ] ||
       [ -e "$state/stop.request" ] || [ -L "$state/stop.request" ] ||
       [ -e "$state/stopped" ] || [ -L "$state/stopped" ] ||
       { { [ -e "$state/transact.owner" ] || [ -L "$state/transact.owner" ]; } &&
         ! grouped_txn_live; }; then
        lock_drop; return 1
    fi
    nonce=$(cat "$state/nonce") || { lock_drop; return 1; }
    arm=$(cat "$state/arm") || { lock_drop; return 1; }
    epochs=$(cat "$state/epochs") || { lock_drop; return 1; }
    if [ "$role" = root ]; then
        ifindex=$(cat "$state/ifindex.6") || { lock_drop; return 1; }
        if [ "$band" = rtt ]; then
            grouped_txn_live || { lock_drop; return 1; }
            vm_only && file_owned "$preopen_helper" 755 &&
                [ "$(stat -c '%h' "$preopen_helper" 9>&-)" = 1 ] || {
                    lock_drop; return 1;
                }
            set -- "$preopen_helper" probe_prepare "$arm" "$nonce" "$ifindex"
        else
            vm_child_launch_diag before_target_read
            target=$(published_target) || { lock_drop; return 1; }
            vm_child_launch_diag before_preopen_ready
            preopen_ready &&
                file_owned "$state/child.rtt.target.ready" 600 &&
                [ "$(stat -c '%h' "$state/child.rtt.target.ready" 9>&-)" = 1 ] &&
                { read -r rb rn rp rs ri rt < "$state/child.rtt.target.ready"; \
                  [ "$rb" = "$boot" ] && [ "$rn" = "$nonce" ] &&
                  [ "$ri" = "$ifindex" ] && [ "$rt" = "$target" ] &&
                  [ "$(cat "$state/child.rtt.owner" 9>&-)" = "$rb $rn $rp $rs" ] &&
                  [ "$(cat "$state/child.rtt.target.ready" 9>&-)" = "$rb $rn $rp $rs $ri $rt" ]; } || {
                    lock_drop; return 1;
                }
            vm_child_launch_diag preopen_ready
            interval=$(cat "$state/interval") || { lock_drop; return 1; }
            set -- "$helper" tx "$arm" "$nonce" "$ifindex" "$target" "$interval" "$epochs"
        fi
    else
        ifindex=$(cat "$state/ifindex.$band") || { lock_drop; return 1; }
        set -- "$helper" rx "$arm" "$band" "$nonce" "$ifindex" "$epochs"
    fi
    # All potentially failing argument reads precede this immutable intent.
    # A crash after intent but before child-owned receipt stays quarantined.
    grouped_once "$state/launch.$band.intent" "$boot $nonce $band" || {
        lock_drop; return 1;
    }
    vm_child_launch_diag intent_committed
    # A child writes its own exact identity before exec. A respawned watcher
    # never launches again; missing receipt stays quarantined for review.
    sh -c '
        owner=$1; approved=$2; deadline_file=$3; stop_file=$4
        boot=$5; nonce=$6; band=$7; vm_state=$8; shift 8
        vm=/tmp/wmesh-disposable-vm-authorized
        pause=/tmp/wmesh-matched-service-v1-vm-pause-before-receipt
        pause_udp=/tmp/wmesh-matched-service-v1-vm-pause-udp-before-owner
        if [ -f "$vm" ] && [ ! -L "$vm" ] &&
           [ "$(stat -c "%u:%a" "$vm")" = 0:600 ] &&
           [ "$(cat "$vm")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] &&
           { cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null |
             tr "\000" "\n" | grep -Eiq "qemu|linux,dummy-virt"; }; then
            if [ -e "$pause" ] || { [ "$band" = 0 ] && [ -e "$pause_udp" ]; }; then
                if [ "$band" = 0 ] && [ -e "$pause_udp" ]; then
                    vp=$$; vline=$(cat "/proc/$vp/stat") || exit 2
                    case "$vline" in "$vp "*) :;; *) exit 2;; esac
                    vtail=${vline##*) }; [ "$vtail" != "$vline" ] || exit 2
                    vs=$(printf "%s\n" "$vtail" | awk "NF >= 20 {print \$20}") || exit 2
                    case "$vs" in ""|*[!0-9]*) exit 2;; esac
                    [ ! -e "$vm_state/vm.pause.0.identity" ] &&
                        [ ! -L "$vm_state/vm.pause.0.identity" ] || exit 2
                    printf "%s %s %s %s\n" "$boot" "$nonce" "$vp" "$vs" \
                        > "$vm_state/vm.pause.0.identity" || exit 2
                fi
                : > "$vm_state/pause.$band.entered" || exit 2
            fi
            while [ -e "$pause" ] ||
                  { [ "$band" = 0 ] && [ -e "$pause_udp" ]; }; do sleep 1; done
        fi
        p=$$; line=$(cat "/proc/$p/stat") || exit 2
        case "$line" in "$p "*) :;; *) exit 2;; esac
        tail=${line##*) }
        [ "$tail" != "$line" ] || exit 2
        s=$(printf "%s\n" "$tail" | awk "NF >= 20 {print \$20}") || exit 2
        case "$s" in ""|*[!0-9]*) exit 2;; esac
        printf "%s %s %s %s\n" "$boot" "$nonce" "$p" "$s" > "$owner" || exit 2
        i=0
        while [ ! -e "$approved" ]; do
            i=$((i+1)); [ "$i" -le 3 ] || exit 2
            sleep 1
        done
        [ -f "$approved" ] && [ ! -L "$approved" ] &&
            [ "$(cat "$approved")" = "$boot $nonce $p $s" ] || exit 2
        now=$(awk "{split(\$1,a,\".\");print a[1]}" /proc/uptime) || exit 2
        [ "$now" -lt "$(cat "$deadline_file")" ] &&
            [ ! -e "$stop_file" ] || exit 2
        ulimit -t 20 && ulimit -f 65536 || exit 2
        exec "$@"
    ' _ "$state/child.$band.owner" "$state/child.$band.approved" \
        "$state/deadline" "$state/stop.request" \
        "$boot" "$nonce" "$band" "$state" "$@" \
        > "$state/flow.$band.csv" 2> "$state/flow.$band.err" 9>&- &
    spawned=$!
    i=0
    until receipt "$band"; do
        i=$((i+1)); [ "$i" -le 3 ] || {
            : > "$state/quarantine"
            : > "$state/stop.request"
            lock_drop; return 1;
        }
        sleep 1
    done
    [ "$cp" = "$spawned" ] && alive "$cp" "$cs" || {
        : > "$state/quarantine"
        : > "$state/stop.request"
        lock_drop; return 1;
    }
    grouped_once "$state/child.$band.approved" "$boot $nonce $cp $cs" || {
        : > "$state/quarantine"
        : > "$state/stop.request"
        lock_drop; return 1;
    }
    vm_child_launch_diag approved
    lock_drop
    vm_child_launch_diag lock_released
}
reserve_launch() {
    lock_take || return 1
    if ! ledger_ready || [ -e "$state/watch.freeze" ] || [ -L "$state/watch.freeze" ] ||
       { { [ -e "$state/transact.owner" ] || [ -L "$state/transact.owner" ]; } &&
         ! grouped_txn_live; } ||
       [ ! -e "$state/active" ] || [ -L "$state/active" ] ||
       [ -e "$state/stop.request" ] ||
       [ -e "$state/stopped" ] || [ -e "$state/launch.5.intent" ] ||
       [ -e "$state/launch.6.intent" ] || [ -e "$state/launch.0.intent" ] ||
       { [ "$role" = relay ] && [ -e "$state/launch.rtt.intent" ]; } ||
       { [ "$role" = root ] && [ ! -e "$state/launch.target" ]; }; then
        lock_drop; return 1
    fi
    lock_drop
}
watch() {
    owned
    pair=$(proc_pair "$$") || fail watcher_identity
    read -r code start <<EOF
$pair
EOF
    pause=/tmp/wmesh-matched-service-v1-vm-pause-before-initial
    if vm_only && [ -e "$pause" ]; then
        : > "$state/initial.pause.entered"
        while [ -e "$pause" ]; do sleep 1; done
    fi
    ledger_register "$start" || fail watcher_generation
    file_owned "$state/watch.initial" 600 || fail initial_receipt
    read -r ib in ip is < "$state/watch.initial" || fail initial_receipt
    [ "$ib" = "$boot" ] && [ "$in" = "$(cat "$state/nonce")" ] &&
        num "$ip" && num "$is" || fail initial_receipt
    ledger_ready || fail watcher_ledger
    deadline=$(cat "$state/deadline") || fail deadline_read
    num "$deadline" || fail deadline_invalid
    if [ -e "$state/launch.5.intent" ] || [ -e "$state/launch.6.intent" ] ||
       [ -e "$state/launch.0.intent" ] ||
       [ -e "$state/launch.rtt.intent" ] ||
       [ -L "$state/launch.rtt.intent" ]; then
        : > "$state/quarantine"
        : > "$state/stop.request"
        while ! finish; do sleep 1; done
    elif [ ! -e "$state/stop.request" ] && [ "$(mono)" -lt "$deadline" ]; then
        if [ "$role" = root ]; then
            while [ ! -e "$state/transact.owner" ] &&
                  [ ! -L "$state/transact.owner" ] &&
                  [ ! -e "$state/stop.request" ] &&
                  [ "$(mono)" -lt "$deadline" ]; do sleep 1; done
            if [ ! -e "$state/stop.request" ] && [ "$(mono)" -lt "$deadline" ]; then
                if ! child_launch rtt; then
                    [ -e "$state/stop.request" ] || fail launch_rtt
                fi
            fi
            while ! published_target >/dev/null 2>&1 &&
                  [ ! -e "$state/stop.request" ] &&
                  [ "$(mono)" -lt "$deadline" ]; do sleep 1; done
        fi
        if [ ! -e "$state/stop.request" ] && [ "$(mono)" -lt "$deadline" ] &&
           { [ "$role" = relay ] || published_target >/dev/null 2>&1; }; then
            binary_ok && identity_ok || {
                : > "$state/stop.request"
                fail prelaunch_identity
            }
            if ! reserve_launch; then
                [ -e "$state/stop.request" ] || fail launch_reservation
            fi
            if [ "$role" = relay ]; then
                for band in $(active_bands); do
                    if ! child_launch "$band"; then
                        [ -e "$state/stop.request" ] || fail launch_rx
                        break
                    fi
                    # Disposable VM fault interleaving only: stop after the
                    # first C receiver is owned, before the next intent.
                    if [ "$(cat "$state/arm")" = C ] && [ "$band" = 6 ] && vm_only; then
                        pause=/tmp/wmesh-matched-service-v1-vm-pause-relay-between
                        if [ -e "$pause" ]; then
                            : > "$state/vm.relay.between.entered"
                            while [ -e "$pause" ]; do sleep 1; done
                        fi
                    fi
                done
            else
                target=$(published_target) || fail target_read
                while [ "$((target - $(mono_ns)))" -gt 9000000000 ] &&
                      [ ! -e "$state/stop.request" ] &&
                      [ "$(mono)" -lt "$deadline" ]; do sleep 1; done
                if [ ! -e "$state/stop.request" ] && [ "$(mono)" -lt "$deadline" ]; then
                    if ! child_launch 0; then
                        [ -e "$state/stop.request" ] || fail launch_tx
                    fi
                fi
            fi
        fi
    fi
    while [ "$(mono)" -lt "$deadline" ] && [ ! -e "$state/stop.request" ]; do
        if [ -e "$state/transact.owner" ] || [ -L "$state/transact.owner" ]; then
            grouped_txn_live || : > "$state/stop.request"
        fi
        identity_ok || : > "$state/stop.request"
        sleep 1
    done
    : > "$state/stop.request"
    while ! finish; do : > "$state/quarantine"; sleep 1; done
    while :; do sleep 5; done
}
preflight() {
    [ "$#" -eq 10 ] && [ "$3" = "$trial" ] && [ "$4" = "$boot" ] &&
        hex32 "$5" && [ "$5" = "$trial" ] && num "$6" && num "$7" &&
        num "$9" && num "${10}" || fail arguments
    case "$8" in A|B|C) :;; *) fail arm_argument;; esac
    [ "$9" -ge 50000 ] && [ "$9" -le 100000000 ] &&
        [ "${10}" -ge 100 ] && [ "${10}" -le 250000 ] &&
        [ "$(( (${10} - 1) * $9 ))" -lt 12000000000 ] || fail schedule_argument
    [ ! -e "$state" ] && [ ! -L "$state" ] || fail prior_state
    listing=$(ubus -S call service list "{\"name\":\"$service\"}") || fail service_read
    [ "$listing" = '{}' ] || fail service_preexisting
    prior_idle || fail overlapping_or_unverified_prior_trial
    [ -d "$stage" ] && [ ! -L "$stage" ] &&
        [ "$(stat -c '%u:%a' "$stage")" = 0:700 ] &&
        file_owned "$stage/guard.sh" 755 && file_owned "$init" 755 &&
        binary_ok || fail stage_identity_or_binary
    [ ! -e /etc/rc.d/S*"$service" ] || fail autostart_enabled
    for band in 5 6; do
        if [ "$role" = root ]; then dev=br-lan; else
            dev=wmbhsta1; [ "$band" != 6 ] || dev=wmbhsta0
        fi
        expected=$6; [ "$band" != 6 ] || expected=$7
        [ "$(cat "/sys/class/net/$dev/ifindex")" = "$expected" ] || fail ifindex
        [ "$role" = root ] || [ ! -e "/sys/class/net/$dev/master" ] || fail bridge
    done
}

case "$action" in
preflight)
    preflight "$@"
    echo matched_service=preflight_ok;;
arm)
    [ "$0" = "$stage/guard.sh" ] || fail path_changed
    admission_lock || fail admission_lock
    preflight "$@"
    mkdir -m 0700 "$state" || fail state_create
    printf '%s\n' "$boot" > "$state/boot"
    printf '%s\n' "$role" > "$state/role"
    printf '%s\n' "$5" > "$state/nonce"
    printf '%s\n' "$6" > "$state/ifindex.5"
    printf '%s\n' "$7" > "$state/ifindex.6"
    printf '%s\n' "$8" > "$state/arm"
    printf '%s\n' "$9" > "$state/interval"
    printf '%s\n' "${10}" > "$state/epochs"
    printf '%s\n' "$(($(mono)+100))" > "$state/deadline"
    : > "$state/active"
    if [ "$role" = root ]; then
        [ -f "$lockfd_helper" ] && [ ! -L "$lockfd_helper" ] &&
            [ "$(stat -c '%u:%a:%h' "$lockfd_helper")" = 0:755:1 ] ||
            fail lockfd_binary
        "$lockfd_helper" init "$trial" >/dev/null || fail lockfd_init
    fi
    admission_drop
    identity_ok || fail interface_identity
    "$init" start || fail watch_start
    i=0
    until watch_registered; do
        i=$((i+1)); [ "$i" -le 5 ] || fail watch_not_ready
        sleep 1
    done
    file_owned "$state/watch.initial" 600 || fail arm_watcher_receipt
    read -r ab an ap as < "$state/watch.initial" || fail arm_watcher_receipt
    [ "$ab" = "$boot" ] && [ "$an" = "$(cat "$state/nonce")" ] &&
        num "$ap" && num "$as" &&
        { alive "$ap" "$as" || exact_gone "$ap" "$as"; } || fail arm_watcher_receipt
    if [ "$role" = relay ]; then
        i=0
        receivers_ready() {
            arm=$(cat "$state/arm") || return 1
            epochs=$(cat "$state/epochs") || return 1
            for band in $(active_bands); do
                receipt "$band" && alive "$cp" "$cs" &&
                grep -q "^# ready=1 role=rx arm=$arm path=$band epochs=$epochs " \
                    "$state/flow.$band.csv" || return 1
            done
        }
        until receivers_ready; do
            i=$((i+1)); [ "$i" -le 6 ] || fail receivers_not_ready
            sleep 1
        done
    fi
    echo "matched_service=armed deadline=$(cat "$state/deadline")";;
launch)
    [ "$role" = root ] && [ "$#" -eq 4 ] || fail arguments
    [ "$4" = auto ] || fail preopen_requires_auto
    owned
    [ -e "$state/active" ] && [ ! -e "$state/stopped" ] &&
        [ ! -e "$state/stop.request" ] && [ ! -e "$state/launch.target" ] || fail terminal
    watch_registered && binary_ok && identity_ok || fail identity
    now=$(mono_ns) || fail clock_read
    num "$now" || fail clock_read
    if [ -e "$state/transact.owner" ] || [ -L "$state/transact.owner" ]; then
        file_owned "$state/launch.prepare" 600 || fail grouped_prepare_missing
        grouped_txn_live && file_owned "$state/launch.approved" 600 ||
            fail grouped_not_approved
        [ "$(cat "$state/launch.approved")" = "$boot $trial" ] ||
            fail grouped_not_approved
        read -r pb pn pr prepared expiry < "$state/launch.prepare" || fail grouped_prepare
        [ "$pb" = "$boot" ] && [ "$pn" = "$trial" ] && [ "$pr" = root ] &&
            num "$prepared" && num "$expiry" && [ "$now" -le "$expiry" ] ||
            fail grouped_prepare_expired
    else
        fail auto_requires_grouped_owner
    fi
    lock_take || fail launch_lock
    if [ ! -e "$state/active" ] || [ -e "$state/stop.request" ] ||
       [ -e "$state/stopped" ] || [ -e "$state/launch.target" ] ||
       [ -e "$state/launch.0.intent" ] ||
       [ ! -e "$state/launch.rtt.intent" ] ||
       [ -L "$state/launch.rtt.intent" ]; then
        lock_drop; fail launch_raced_stop
    fi
    grouped_txn_live && preopen_ready &&
        grouped_remaining 70 || { lock_drop; fail preopen_not_ready; }
    read -r lb ln sd si ld li < "$state/tx.lock.identity" || {
        lock_drop; fail lock_identity;
    }
    lock_drop
    # Native publisher takes this exact lock and rechecks lease, owner,
    # watcher, socket-ready and stop at the actual no-clobber link point.
    vm_publisher=0
    if vm_only; then
        vm_publisher=1
        vm_pub_entry=$(mono_ns 9>&- 2>/dev/null || printf unknown)
        printf 'entry_mono_ns=%s\n' "$vm_pub_entry" \
            > "$state/vm.publisher.bracket" 9>&- 2>/dev/null || :
    fi
    if "$target_publisher" publish "$trial" "$(cat "$state/ifindex.6")" \
        "$sd" "$si" "$ld" "$li" >/dev/null; then
        pub_rc=0
    else
        pub_rc=$?
    fi
    if [ "$vm_publisher" -eq 1 ]; then
        vm_pub_return=$(mono_ns 9>&- 2>/dev/null || printf unknown)
        printf 'return_mono_ns=%s rc=%s\n' "$vm_pub_return" "$pub_rc" \
            >> "$state/vm.publisher.bracket" 9>&- 2>/dev/null || :
    fi
    [ "$pub_rc" -eq 0 ] || fail target_publish
    lock_take || fail target_recheck_lock
    target=$(published_target) || { lock_drop; fail target_uncommitted; }
    lock_drop
    i=0
    arm=$(cat "$state/arm") || fail arm_read
    rootif=$(cat "$state/ifindex.6") || fail ifindex_read
    target=$(published_target) || fail target_read
    rtt_poll_limit=2
    if [ "$4" = auto ]; then rtt_poll_limit=3; fi
    until receipt rtt && alive "$cp" "$cs" &&
          file_owned "$state/child.rtt.target.ready" 600 &&
          [ "$(cat "$state/child.rtt.target.ready")" = "$boot $trial $cp $cs $rootif $target" ] &&
          grep -qx "# ready=1 arm=$arm epochs=600 rate_pps=20 payload_bytes=64 ifindex=$rootif load_start_mono_ns=$target" \
              "$state/flow.rtt.csv"; do
        i=$((i+1))
        if [ "$i" -gt "$rtt_poll_limit" ]; then
            # VM-only failure evidence stays off the readiness hot path.
            # Earlier diagnostic /proc and file scans can delay the mock
            # header enough to create a QEMU-only false refusal.
            vm_rtt_poll "$i"
            fail rtt_not_ready
        fi
        # Wait one more second only while the RTT helper's target-minus-10.1s
        # readiness cutoff remains reachable. Recheck after the next wake.
        remaining_now=$(mono_ns) || fail rtt_clock
        num "$remaining_now" &&
            [ "$((target-remaining_now))" -gt 11100000000 ] || fail idle_window_missed
        pause=/tmp/wmesh-matched-service-v1-vm-pause-before-third-rtt-poll
        if [ "$i" -eq 3 ] && vm_only && [ -e "$pause" ]; then
            : > "$state/vm.rtt.pause.entered" || :
            while [ -e "$pause" ]; do sleep 1; done
        fi
        sleep 1
    done
    remaining_now=$(mono_ns) || fail rtt_clock
    num "$remaining_now" &&
        [ "$((target-remaining_now))" -gt 10100000000 ] || fail idle_window_missed
    i=0
    until receipt 0 && alive "$cp" "$cs" &&
          grep -q "^# ready=1 role=tx arm=$arm path=0 " \
              "$state/flow.0.csv"; do
        i=$((i+1)); [ "$i" -le 10 ] || fail sender_not_ready
        sleep 1
    done
    watch_registered || fail watcher_changed
    pause=/tmp/wmesh-matched-service-v1-vm-pause-before-launch-final
    if vm_only && [ -e "$pause" ]; then
        : > "$state/launch.final.pause.entered"
        while [ -e "$pause" ]; do sleep 1; done
    fi
    lock_take || fail launch_final_lock
    if [ ! -e "$state/active" ] || [ -e "$state/stop.request" ] ||
       [ -e "$state/stopped" ] ||
       [ "$(published_target 2>/dev/null || :)" != "$target" ] ||
       ! preopen_ready; then
        lock_drop; fail launch_raced_stop
    fi
    if { [ -e "$state/transact.owner" ] || [ -L "$state/transact.owner" ]; } &&
       ! grouped_txn_live; then
        : > "$state/stop.request"
        lock_drop; fail grouped_txn_lost_after_launch
    fi
    echo matched_service=launched
    lock_drop;;
prepare)
    [ "$role" = root ] && [ "$#" -eq 3 ] || fail grouped_arguments
    owned
    watch_registered && grouped_remaining 70 || fail grouped_prepare_margin
    i=0
    until file_owned "$state/transact.owner" 600; do
        i=$((i+1)); [ "$i" -le 3 ] && grouped_remaining 70 ||
            fail grouped_prepare_owner
        sleep 1
    done
    lock_take || fail grouped_prepare_lock
    [ -e "$state/active" ] && [ ! -e "$state/stop.request" ] &&
        [ ! -e "$state/launch.target" ] && [ ! -e "$state/quarantine" ] &&
        [ ! -e "$state/watch.freeze" ] &&
        grouped_txn_live || {
            lock_drop; fail grouped_prepare_owner;
        }
    ledger_ready && preopen_ready || {
            lock_drop; fail grouped_prepare_owner;
        }
    prepared=$($rtt_helper clock 9>&-) || { lock_drop; fail grouped_clock; }
    num "$prepared" || { lock_drop; fail grouped_clock; }
    expiry=$((prepared+6000000000))
    grouped_once "$state/launch.prepare" "$boot $trial root $prepared $expiry" || {
        lock_drop; fail grouped_prepare_receipt;
    }
    lock_drop
    printf 'prepared %s %s %s\n' "$boot" "$trial" "$expiry";;
commit)
    [ "$role" = root ] && [ "$#" -eq 3 ] || fail grouped_arguments
    owned
    file_owned "$state/launch.prepare" 600 || fail grouped_prepare_missing
    read -r pb pn pr prepared expiry < "$state/launch.prepare" || fail grouped_prepare
    [ "$pb" = "$boot" ] && [ "$pn" = "$trial" ] && [ "$pr" = root ] &&
        num "$prepared" && num "$expiry" || fail grouped_prepare
    clock=$($rtt_helper clock) || fail grouped_clock
    num "$clock" && [ "$clock" -le "$expiry" ] || fail grouped_prepare_expired
    pause=/tmp/wmesh-matched-service-v1-vm-pause-before-approval
    if vm_only && [ -e "$pause" ]; then
        : > "$state/commit.before-approval.entered"
        while [ -e "$pause" ]; do sleep 1; done
    fi
    lock_take || fail grouped_commit_lock
    clock=$($rtt_helper clock 9>&-) || { lock_drop; fail grouped_clock; }
    num "$clock" && [ "$clock" -le "$expiry" ] &&
        [ ! -e "$state/stop.request" ] && [ ! -e "$state/quarantine" ] &&
        [ ! -e "$state/launch.target" ] && ledger_ready &&
        grouped_txn_live && preopen_ready &&
        grouped_once "$state/launch.approved" "$boot $trial" || {
            lock_drop; fail grouped_commit_admission;
        }
    lock_drop
    pause=/tmp/wmesh-matched-service-v1-vm-pause-after-approval
    if vm_only && [ -e "$pause" ]; then
        : > "$state/commit.after-approval.entered"
        while [ -e "$pause" ]; do sleep 1; done
    fi
    "$lockfd_helper" exec "$trial" launch auto >/dev/null || fail grouped_launch
    grouped_txn_live || { : > "$state/stop.request"; fail grouped_txn_lost_after_launch; }
    target=$(published_target) || fail grouped_target_read
    num "$target" || fail grouped_target_shape
    grouped_once "$state/launch.ready" "$boot $trial $target" || fail grouped_launch_receipt
    printf 'committed %s %s %s\n' "$boot" "$trial" "$target";;
transact)
    # SOURCE-ONLY prototype: host live admission remains false. The watcher
    # independently stops traffic at its existing 100-second deadline.
    [ "$#" -eq 3 ] || fail grouped_arguments
    owned
    binary_ok && identity_ok && watch_registered || fail grouped_identity
    grouped_remaining 70 || fail grouped_margin
    pair=$(proc_pair "$$") || fail grouped_self_proc
    read -r state_code self_start <<EOF
$pair
EOF
    case "$state_code" in R|S) :;; *) fail grouped_self_state;; esac
    num "$self_start" || fail grouped_self_start
    lock_take || fail grouped_lock
    [ -e "$state/active" ] && [ ! -L "$state/active" ] &&
        [ ! -e "$state/stop.request" ] && [ ! -L "$state/stop.request" ] &&
        [ ! -e "$state/watch.freeze" ] && [ ! -L "$state/watch.freeze" ] &&
        [ ! -e "$state/quarantine" ] && [ ! -L "$state/quarantine" ] &&
        ledger_ready && grouped_remaining 70 || { lock_drop; fail grouped_admission; }
    grouped_once "$state/transact.owner" "$boot $trial $role $$ $self_start" || {
        lock_drop; fail grouped_owner;
    }
    pause=/tmp/wmesh-matched-service-v1-vm-pause-after-transact-owner
    if vm_only && [ -e "$pause" ]; then
        : > "$state/vm.transact.owner.entered" || {
            lock_drop; fail vm_transact_pause;
        }
        while [ -e "$pause" ]; do sleep 1; done
    fi
    lock_drop
    target=-
    if [ "$role" = root ]; then
        while [ ! -e "$state/launch.ready" ]; do
            [ ! -L "$state/launch.ready" ] &&
                [ ! -e "$state/stop.request" ] && [ ! -e "$state/quarantine" ] &&
                grouped_remaining 20 || fail grouped_commit_missing
            if [ -e "$state/launch.prepare" ]; then
                read -r pb pn pr prepared expiry < "$state/launch.prepare" || fail grouped_prepare
                [ "$pb" = "$boot" ] && [ "$pn" = "$trial" ] &&
                    [ "$pr" = root ] && num "$prepared" && num "$expiry" ||
                    fail grouped_prepare
                clock=$($rtt_helper clock) || fail grouped_clock
                # Approval authority ended at expiry in commit/launch. Waiting
                # for the already approved TX child has a separate bound.
                [ "$clock" -le "$((expiry+20000000000))" ] ||
                    fail grouped_completion_expired
            fi
            sleep 1
        done
        file_owned "$state/launch.ready" 600 || fail grouped_launch_receipt
        read -r lb ln target < "$state/launch.ready" || fail grouped_launch_receipt
        [ "$lb" = "$boot" ] && [ "$ln" = "$trial" ] && num "$target" ||
            fail grouped_launch_receipt
    fi
    while :; do
        [ ! -e "$state/stop.request" ] && [ ! -L "$state/stop.request" ] &&
            [ ! -e "$state/quarantine" ] && [ ! -L "$state/quarantine" ] &&
            grouped_remaining 20 && ledger_ready || fail grouped_window
        if [ "$role" = root ]; then
            clock=$($rtt_helper clock) || fail grouped_clock
            num "$clock" || fail grouped_clock
            if [ "$clock" -ge "$((target+21000000000))" ] &&
               child_gone rtt && child_gone 0; then break; fi
        else
            ready=1
            for band in $(active_bands); do child_gone "$band" || ready=0; done
            [ "$ready" -eq 0 ] || break
        fi
        sleep 1
    done
    "$stage/guard.sh" stop "$role" "$trial" >/dev/null || fail grouped_stop
    "$stage/guard.sh" verify "$role" "$trial" >/dev/null || fail grouped_verify
    pause=/tmp/wmesh-matched-service-v1-vm-pause-before-disarm
    if vm_only && [ -e "$pause" ]; then
        : > "$state/transact.before-disarm.entered"
        while [ -e "$pause" ]; do sleep 1; done
    fi
    "$stage/guard.sh" disarm "$role" "$trial" >/dev/null || fail grouped_disarm
    lock_take || fail grouped_terminal_lock
    [ -e "$state/stopped" ] && [ -e "$state/disarmed" ] &&
        [ -e "$state/watch.freeze" ] && [ ! -e "$state/active" ] &&
        [ ! -L "$state/active" ] && [ ! -e "$state/quarantine" ] &&
        [ ! -L "$state/quarantine" ] && children_gone && ledger_scan || {
            lock_drop; fail grouped_terminal;
        }
    for band in $(active_bands); do
        file_owned "$state/exit.$band.status" 600 &&
            [ "$(cat "$state/exit.$band.status" 9>&-)" = 0 ] || {
                lock_drop; fail grouped_child_status;
            }
    done
    listing=$(ubus -S call service list "{\"name\":\"$service\"}" 9>&-) || {
        lock_drop; fail grouped_service_read;
    }
    [ "$listing" = '{}' ] || { lock_drop; fail grouped_service_present; }
    read -r rb rn rp rs < "$state/watch.post-stop" || {
        lock_drop; fail grouped_watch_receipt;
    }
    [ "$rb" = "$boot" ] && [ "$rn" = "$trial" ] &&
        num "$rp" && num "$rs" && exact_gone "$rp" "$rs" || {
            lock_drop; fail grouped_watch_terminal;
        }
    line="$boot $trial $role $rp $rs $target"
    grouped_once "$state/transact.receipt" "$line" || {
        lock_drop; fail grouped_terminal_receipt;
    }
    lock_drop
    printf 'transact_disarmed %s\n' "$line";;
stop)
    owned
    lock_take || fail stop_lock
    : > "$state/stop.request"
    lock_drop
    i=0
    until [ -e "$state/stopped" ] && [ ! -e "$state/quarantine" ] &&
          children_gone; do
        i=$((i+1)); [ "$i" -le 10 ] || fail stop_unverified
        sleep 1
    done
    echo matched_service=stopped;;
verify)
    owned
    [ -e "$state/stopped" ] && [ ! -e "$state/active" ] &&
        [ ! -e "$state/quarantine" ] && children_gone || fail not_terminal
    echo matched_service=verified_stopped;;
contain)
    # SOURCE-ONLY prototype. Retain the nonce service and stage; never issue
    # a name-based procd stop after a separate PID/command read.
    owned
    lock_take || fail contain_lock
    file_owned "$state/stopped" 600 &&
        [ ! -e "$state/active" ] && [ ! -L "$state/active" ] &&
        file_owned "$state/stop.request" 600 &&
        [ ! -e "$state/quarantine" ] && [ ! -L "$state/quarantine" ] &&
        [ ! -e "$state/watch.freeze" ] && [ ! -L "$state/watch.freeze" ] &&
        [ ! -e "$state/contained" ] && [ ! -L "$state/contained" ] &&
        terminal_child_zero && watch_registered || {
            lock_drop; fail contain_not_terminal;
        }
    read -r cb cn cp cs < "$state/watch.ready" || {
        lock_drop; fail contain_watcher_receipt;
    }
    [ "$cb" = "$boot" ] && [ "$cn" = "$trial" ] &&
        num "$cp" && num "$cs" && ledger_scan &&
        [ "$last_watcher" = "$cb $cn $cp $cs" ] || {
            lock_drop; fail contain_ledger;
        }
    for entry in "$state"/watch.gen.*; do
        read -r eb en es ep et < "$entry" || {
            lock_drop; fail contain_generation;
        }
        if [ "$ep" != "$cp" ] || [ "$et" != "$cs" ]; then
            exact_gone "$ep" "$et" || {
                lock_drop; fail contain_old_watcher_alive;
            }
        fi
    done
    line="$cb $cn $role $cp $cs"
    grouped_once "$state/watch.freeze" "$line" || {
        lock_drop; fail contain_freeze;
    }
    grouped_once "$state/contained" "$line" || {
        lock_drop; fail contain_receipt;
    }
    lock_drop
    "$stage/guard.sh" contain_verify "$role" "$trial" || fail contain_changed
    printf 'matched_service=contained %s\n' "$line";;
contain_verify)
    owned
    file_owned "$state/watch.freeze" 600 &&
        file_owned "$state/contained" 600 &&
        [ "$(stat -c '%h' "$state/watch.freeze")" = 1 ] &&
        [ "$(stat -c '%h' "$state/contained")" = 1 ] || fail contain_missing
    freeze=$(cat "$state/watch.freeze") || fail contain_freeze_read
    [ "$freeze" = "$(cat "$state/contained")" ] || fail contain_receipt_mismatch
    read -r cb cn cr cp cs < "$state/contained" || fail contain_receipt_read
    [ "$cb" = "$boot" ] && [ "$cn" = "$trial" ] &&
        [ "$cr" = "$role" ] && num "$cp" && num "$cs" &&
        [ "$freeze" = "$cb $cn $cr $cp $cs" ] || fail contain_receipt_shape
    file_owned "$state/stopped" 600 &&
        file_owned "$state/stop.request" 600 &&
        [ ! -e "$state/active" ] &&
        [ ! -L "$state/active" ] && [ ! -e "$state/quarantine" ] &&
        [ ! -L "$state/quarantine" ] && terminal_child_zero &&
        watch_registered || fail contain_not_owned
    read -r wb wn wp ws < "$state/watch.ready" || fail contain_ready
    [ "$wb" = "$cb" ] && [ "$wn" = "$cn" ] &&
        [ "$wp" = "$cp" ] && [ "$ws" = "$cs" ] || fail contain_watcher_changed
    echo matched_service=contained_verified;;
disarm)
    owned
    [ ! -e "$state/contained" ] && [ ! -L "$state/contained" ] ||
        fail contained_no_delete
    [ -e "$state/stopped" ] && [ ! -e "$state/active" ] &&
        [ ! -e "$state/quarantine" ] && children_gone || fail not_terminal
    file_owned "$state/active.remove.intent" 600 &&
        [ "$(cat "$state/active.remove.intent")" = "$boot $(cat "$state/nonce")" ] &&
        file_owned "$state/active.remove.done" 600 &&
        remove_owner && exact_gone "$remove_pid" "$remove_start" &&
        [ "$(cat "$state/active.remove.done")" = "$boot $(cat "$state/nonce") $remove_pid $remove_start" ] ||
        fail active_remove_unverified
    file_owned "$state/watch.initial" 600 || fail arm_watcher_receipt
    read -r ib in ip is < "$state/watch.initial" || fail arm_watcher_receipt
    [ "$ib" = "$boot" ] && [ "$in" = "$(cat "$state/nonce")" ] &&
        num "$ip" && num "$is" || fail arm_watcher_receipt
    read -r rb rn rp rs < "$state/watch.ready" || fail watcher_receipt
    [ "$rb" = "$boot" ] && [ "$rn" = "$(cat "$state/nonce")" ] &&
        num "$rp" && num "$rs" || fail watcher_receipt
    if [ ! -e "$state/watch.pre-stop" ]; then
        printf '%s %s %s %s\n' "$rb" "$rn" "$rp" "$rs" > "$state/watch.pre-stop"
    fi
    file_owned "$state/watch.pre-stop" 600 || fail watcher_receipt
    read -r pb pn pp ps < "$state/watch.pre-stop" || fail watcher_receipt
    [ "$pb" = "$boot" ] && [ "$pn" = "$(cat "$state/nonce")" ] &&
        num "$pp" && num "$ps" || fail watcher_receipt
    before=$(ubus -S call service list "{\"name\":\"$service\"}") || fail service_read
    if [ "$before" != '{}' ]; then
        watch_registered || fail watcher_not_owned
        expected_stop_boot=$rb; expected_stop_nonce=$rn
        expected_stop_pid=$rp; expected_stop_start=$rs
        # Disposable VM interleaving: a same-name procd replacement after
        # ownership read must be rejected before issuing name-based stop.
        pause=/tmp/wmesh-matched-service-v1-vm-pause-before-procd-stop
        if vm_only && [ -e "$pause" ]; then
            : > "$state/disarm.before-procd-stop.entered"
            while [ -e "$pause" ]; do sleep 1; done
        fi
        watch_registered || fail watcher_replaced_before_stop
        read -r cb cn cp cs < "$state/watch.ready" || fail watcher_receipt
        [ "$cb" = "$expected_stop_boot" ] &&
            [ "$cn" = "$expected_stop_nonce" ] &&
            [ "$cp" = "$expected_stop_pid" ] &&
            [ "$cs" = "$expected_stop_start" ] ||
            fail watcher_changed_before_stop
        "$init" stop || fail init_stop
    fi
    i=0
    until exact_gone "$ip" "$is" && exact_gone "$pp" "$ps" &&
          exact_gone "$rp" "$rs"; do
        i=$((i+1)); [ "$i" -le 10 ] || fail watcher_still_alive
        sleep 1
    done
    listing=$(ubus -S call service list "{\"name\":\"$service\"}") || fail service_read
    [ "$listing" = '{}' ] || fail service_still_registered
    lock_take || fail freeze_lock
    ledger_scan && [ "$generation" -gt 0 ] || { lock_drop; fail generation_ledger; }
    for entry in "$state"/watch.gen.*; do
        read -r eb en es ep et < "$entry" || { lock_drop; fail generation_read; }
        exact_gone "$ep" "$et" || { lock_drop; fail generation_alive; }
    done
    [ ! -e "$state/watch.freeze" ] && [ ! -L "$state/watch.freeze" ] || {
        lock_drop; fail freeze_preexisting;
    }
    : > "$state/watch.freeze" || { lock_drop; fail freeze_write; }
    lock_drop
    read -r rb2 rn2 rp2 rs2 < "$state/watch.ready" || fail watcher_receipt
    [ "$rb2" = "$boot" ] && [ "$rn2" = "$(cat "$state/nonce")" ] &&
        exact_gone "$rp2" "$rs2" || fail respawned_watcher_alive
    printf '%s %s %s %s\n' "$rb2" "$rn2" "$rp2" "$rs2" > "$state/watch.post-stop"
    [ -e "$state/stopped" ] && [ ! -e "$state/active" ] &&
        [ ! -e "$state/quarantine" ] && children_gone || fail terminal_changed
    [ ! -L "$state/disarmed" ] || fail disarmed_receipt_symlink
    : > "$state/disarmed" || fail disarmed_receipt_write
    file_owned "$state/disarmed" 600 || fail disarmed_receipt_identity
    echo matched_service=disarmed;;
status)
    owned
    printf 'boot=%s trial=%s role=%s deadline=%s\n' "$boot" "$trial" "$role" "$(cat "$state/deadline")"
    printf 'watch_owned=%s stopped=%s quarantine=%s\n' \
        "$(watch_registered && echo yes || echo no)" \
        "$([ -e "$state/stopped" ] && echo yes || echo no)" \
        "$([ -e "$state/quarantine" ] && echo yes || echo no)";;
watch)
    if vm_only; then trap 'vm_watch_exit $?' EXIT; fi
    watch;;
*) fail action;;
esac

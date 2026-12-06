#!/bin/sh
# One fault per fresh disposable OpenWrt VM. Native control contract only.
set -eu
umask 077
lockfd=$1; publisher=$2; preopen=$3; out=$4; mode=$5
nonce=99999999999999999999999999999999
state=/tmp/run/wmesh-matched-service-v1-root-$nonce
boot=$(cat /proc/sys/kernel/random/boot_id) || exit 2
txn_pid=; txn_start=; watch_pid=; watch_start=
child_pid=; child_start=; pub_pid=; pub_start=
case_complete=0
fail() { echo "preopen_vm_error=$1" >&2; exit 1; }
num() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
pair() {
    num "$1" && [ -d "/proc/$1" ] || return 1
    row=$(cat "/proc/$1/stat") || return 1
    case "$row" in "$1 "*') '*) :;; *) return 1;; esac
    tail=${row##*) }; [ "$tail" != "$row" ] || return 1
    set -- $tail; [ "$#" -ge 20 ] || return 1
    code=$1; shift 19; num "$1" || return 1
    printf '%s %s\n' "$code" "$1"
}
live() {
    seen=$(pair "$1") || return 1
    read -r code start <<EOF
$seen
EOF
    [ "$start" = "$2" ] && { [ "$code" = R ] || [ "$code" = S ]; } &&
        kill -0 "$1" 2>/dev/null
}
gone() {
    [ -d "/proc/$1" ] || return 0
    seen=$(pair "$1") || return 1
    read -r code start <<EOF
$seen
EOF
    [ "$start" != "$2" ] || [ "$code" = Z ] || [ "$code" = X ]
}
start_of() {
    seen=$(pair "$1") || return 1
    read -r code start <<EOF
$seen
EOF
    { [ "$code" = R ] || [ "$code" = S ]; } && printf '%s\n' "$start"
}
retire_pid() {
    [ -n "$1" ] || return 0
    if live "$1" "$2"; then kill -TERM "$1" || return 1; fi
    i=0
    until gone "$1" "$2"; do
        i=$((i+1)); [ "$i" -le 5 ] || return 1
        sleep 1
    done
}
cleanup() {
    rc=$1; set +e
    [ -z "$pub_pid" ] || retire_pid "$pub_pid" "$pub_start" || rc=1
    [ -z "$child_pid" ] || retire_pid "$child_pid" "$child_start" || rc=1
    [ -z "$txn_pid" ] || retire_pid "$txn_pid" "$txn_start" || rc=1
    [ -z "$watch_pid" ] || retire_pid "$watch_pid" "$watch_start" || rc=1
    terminal_one() {
        label=$1; pid=$2; start=$3
        [ -n "$pid" ] && [ -n "$start" ] || return 1
        printf '%s %s\n' "$pid" "$start" > "$out/terminal.$label.identity" || return 1
        if [ -d "/proc/$pid" ]; then
            cat "/proc/$pid/stat" > "$out/terminal.$label.proc" || return 1
        else
            printf 'absent\n' > "$out/terminal.$label.proc" || return 1
        fi
        gone "$pid" "$start"
    }
    terminal_one child "$child_pid" "$child_start" || rc=1
    terminal_one transaction "$txn_pid" "$txn_start" || rc=1
    terminal_one watcher "$watch_pid" "$watch_start" || rc=1
    [ -z "$pub_pid" ] || terminal_one publisher "$pub_pid" "$pub_start" || rc=1
    if [ "$rc" -eq 0 ]; then
        printf '%s %s child=%s/%s transaction=%s/%s watcher=%s/%s exact_gone=yes\n' \
            "$boot" "$nonce" "$child_pid" "$child_start" \
            "$txn_pid" "$txn_start" "$watch_pid" "$watch_start" \
            > "$out/terminal.summary" || rc=1
    fi
    [ ! -d "$state" ] || {
        ls -la "$state" > "$out/state-final.ls" 2>&1
        for name in tx.lock.identity publish.intent launch.target publish.done \
                    socket.ready child.rtt.target.ready launch.prepare \
                    launch.approved stop.request child.rtt.owner transact.owner watch.ready; do
            file=$state/$name
            if [ -e "$file" ] || [ -L "$file" ]; then
                ls -ldn "$file" > "$out/$name.stat" 2>&1
                if [ -f "$file" ] && [ ! -L "$file" ]; then
                    cp "$file" "$out/$name" 2>/dev/null || rc=1
                    sha256sum "$file" > "$out/$name.sha256" 2>/dev/null || rc=1
                fi
            fi
        done
    }
    ip link del t2br 2>/dev/null || rc=1
    ip -4 -o addr show dev br-lan > "$out/addr.after" 2>/dev/null || rc=1
    ip -4 route get 192.168.1.2 from 192.168.1.1 > "$out/route.after" 2>/dev/null || rc=1
    [ "$(cat "$out/addr.after")" = "$before_addr" ] || rc=1
    [ "$(cat "$out/route.after")" = "$before_route" ] || rc=1
    [ ! -e /sys/class/net/t2br ] || rc=1
    if [ "$rc" -eq 0 ] && [ "$case_complete" -eq 1 ]; then
        printf 'preopen_%s=passed\n' "$mode"
    else
        rc=1
    fi
    exit "$rc"
}
case "$mode" in normal|delayed-handoff|visible-no-done|stop-after-link|lock-swap|stop-first|owner-death|preopen-timeout|withheld-readback) :;; *) fail mode;; esac
[ "$(id -u)" = 0 ] && grep -qi openwrt /etc/os-release &&
    [ -f /tmp/wmesh-disposable-vm-authorized ] &&
    [ "$(cat /tmp/wmesh-disposable-vm-authorized)" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] &&
    [ ! -e /sys/class/net/eth5 ] && [ ! -e /sys/class/net/wmbhsta0 ] &&
    [ ! -e /sys/class/net/t2br ] &&
    [ ! -e "$out" ] && [ ! -L "$out" ] &&
    [ ! -e "$state" ] && [ ! -L "$state" ] || fail disposable
for bin in "$lockfd" "$publisher" "$preopen"; do
    [ -f "$bin" ] && [ ! -L "$bin" ] &&
        [ "$(stat -c '%u:%g:%a:%h' "$bin")" = 0:0:700:1 ] || fail binary
done
mkdir -m 0700 "$out" || fail out
before_addr=$(ip -4 -o addr show dev br-lan) || fail before_addr
before_route=$(ip -4 route get 192.168.1.2 from 192.168.1.1) || fail before_route
printf '%s\n' "$before_addr" > "$out/addr.before"
printf '%s\n' "$before_route" > "$out/route.before"
trap 'cleanup $?' EXIT
ip link add t2br type bridge || fail bridge_add
ip addr add 198.18.6.1/30 dev t2br || fail addr6
ip addr add 198.18.5.1/30 dev t2br || fail addr5
ip link set t2br up || fail bridge_up
idx=$(cat /sys/class/net/t2br/ifindex) || fail ifindex
mkdir -m 0700 "$state" || fail state
printf '%s\n' "$boot" > "$state/boot"
printf '%s\n' "$nonce" > "$state/nonce"
printf 'root\n' > "$state/role"
printf 'A\n' > "$state/arm"
printf '%s\n' "$idx" > "$state/ifindex.6"
: > "$state/active"
"$lockfd" init "$nonce" > "$out/lock-init.out" 2> "$out/lock-init.err" || fail lock_init
now=$($publisher clock) || fail clock
num "$now" || fail clock
printf '%s\n' "$((now / 1000000000 + 100))" > "$state/deadline"
sleep 90 & txn_pid=$!
sleep 90 & watch_pid=$!
txn_start=$(start_of "$txn_pid") || fail txn_start
watch_start=$(start_of "$watch_pid") || fail watch_start
printf '%s %s root %s %s\n' "$boot" "$nonce" "$txn_pid" "$txn_start" > "$state/transact.owner"
printf '%s %s %s %s\n' "$boot" "$nonce" "$watch_pid" "$watch_start" > "$state/watch.ready"
hold_child=/tmp/wmesh-rtt-preopen-vm-hold-child-$nonce
if [ "$mode" = lock-swap ]; then
    : > "$hold_child"; chmod 0600 "$hold_child"
fi
sh -c '
    state=$1; boot=$2; nonce=$3; idx=$4; helper=$5
    p=$$; row=$(cat "/proc/$p/stat") || exit 2
    tail=${row##*) }; set -- $tail; [ "$#" -ge 20 ] || exit 2
    s=${20}; case "$s" in ""|*[!0-9]*) exit 2;; esac
    printf "%s %s %s %s\n" "$boot" "$nonce" "$p" "$s" > "$state/child.rtt.owner" || exit 2
    i=0
    while [ ! -e "$state/child.rtt.approved" ]; do
        i=$((i+1)); [ "$i" -le 5 ] || exit 2
        sleep 1
    done
    exec "$helper" probe_prepare A "$nonce" "$idx"
' _ "$state" "$boot" "$nonce" "$idx" "$preopen" \
    > "$out/child.out" 2> "$out/child.err" &
child_pid=$!; child_start=$(start_of "$child_pid") || fail child_start
i=0
until [ -f "$state/child.rtt.owner" ]; do
    i=$((i+1)); [ "$i" -le 5 ] || fail child_owner_wait
    sleep 1
done
[ "$(cat "$state/child.rtt.owner")" = "$boot $nonce $child_pid $child_start" ] || fail child_owner
cp "$state/child.rtt.owner" "$state/child.rtt.approved" || fail child_approve
i=0
until [ -f "$state/socket.ready" ]; do
    i=$((i+1)); [ "$i" -le 8 ] || fail socket_wait
    sleep 1
done
[ "$(cat "$state/socket.ready")" = "$boot $nonce $child_pid $child_start $idx" ] &&
    live "$child_pid" "$child_start" || fail socket_owner
[ ! -e "$state/launch.target" ] && [ ! -e "$state/publish.done" ] &&
    [ ! -s "$out/child.out" ] || fail pretarget_output
printf '%s %s %s %s %s\n' "$boot" "$nonce" "$child_pid" "$child_start" "$idx" > "$out/socket-owned"
prepare() {
    clock=$($publisher clock) || fail prepare_clock
    printf '%s %s root %s %s\n' "$boot" "$nonce" "$clock" "$((clock+6000000000))" > "$state/launch.prepare"
    printf '%s %s\n' "$boot" "$nonce" > "$state/launch.approved"
}
set -- $(cat "$state/tx.lock.identity")
[ "$#" -eq 6 ] && [ "$1" = "$boot" ] && [ "$2" = "$nonce" ] || fail lock_identity
sd=$3; si=$4; ld=$5; li=$6
write_stop_locked() {
    [ ! -L "$state/tx.lock" ] &&
        [ "$(stat -c '%d:%i' "$state/tx.lock")" = "$ld:$li" ] || fail stop_lock_path
    exec 9< "$state/tx.lock" || fail stop_lock_open
    i=0
    until flock -n 9; do
        i=$((i+1)); [ "$i" -le 3 ] || fail stop_lock_acquire
        sleep 1
    done
    [ "$(stat -L -c '%d:%i' /proc/self/fd/9)" = "$ld:$li" ] &&
        [ ! -e "$state/stop.request" ] && [ ! -L "$state/stop.request" ] ||
        fail stop_lock_identity
    : > "$state/stop.request" || fail stop_write
    flock -u 9 || fail stop_unlock
    exec 9<&-
}
publish() {
    "$publisher" publish "$nonce" "$idx" "$sd" "$si" "$ld" "$li" \
        > "$out/publish.out" 2> "$out/publish.err"
}
child_refused() {
    i=0
    until gone "$child_pid" "$child_start"; do
        i=$((i+1)); [ "$i" -le 30 ] || fail child_still_live
        sleep 1
    done
    wait "$child_pid" && fail unexpected_child_success || child_rc=$?
    printf '%s\n' "$child_rc" > "$out/child.rc"
    [ "$child_rc" -eq 2 ] && [ ! -s "$out/child.out" ] &&
        [ ! -e "$state/child.rtt.target.ready" ] &&
        [ ! -L "$state/child.rtt.target.ready" ] || fail child_false_accept
}
case "$mode" in
normal|delayed-handoff)
    if [ "$mode" = delayed-handoff ]; then
        before_delay=$($publisher clock) || fail delay_clock_before
        sleep 4
        after_delay=$($publisher clock) || fail delay_clock_after
        printf '%s %s\n' "$before_delay" "$after_delay" > "$out/preprepare-delay.ns"
        [ "$((after_delay-before_delay))" -ge 3600000000 ] || fail delay_short
    fi
    prepare; publish || fail publish
    [ -f "$state/publish.done" ] && [ ! -L "$state/publish.done" ] || fail no_done
    i=0
    until [ -f "$state/child.rtt.target.ready" ]; do
        i=$((i+1)); [ "$i" -le 5 ] || fail target_ready_wait
        sleep 1
    done
    i=0
    until grep -q '^# ready=1 arm=A epochs=600' "$out/child.out"; do
        i=$((i+1)); [ "$i" -le 3 ] || fail header
        sleep 1
    done
    :;;
visible-no-done)
    prepare
    marker=/tmp/wmesh-rtt-preopen-vm-fail-before-done-$nonce
    : > "$marker"; chmod 0600 "$marker"
    if publish; then fail unexpected_publish; else rc=$?; fi
    printf '%s\n' "$rc" > "$out/publish.rc"
    live "$child_pid" "$child_start" || fail child_died_before_visible_check
    [ -f "$state/publish.intent" ] && [ ! -L "$state/publish.intent" ] &&
        [ "$(stat -c '%u:%g:%a:%h' "$state/publish.intent")" = 0:0:600:1 ] &&
        [ -f "$state/launch.target" ] && [ ! -L "$state/launch.target" ] &&
        [ "$(stat -c '%u:%g:%a:%h' "$state/launch.target")" = 0:0:600:1 ] ||
        fail visible_target_identity
    read -r tb tn ta ti tt < "$state/launch.target" || fail visible_target_read
    [ "$tb" = "$boot" ] && [ "$tn" = "$nonce" ] && [ "$ta" = A ] &&
        [ "$ti" = "$idx" ] && num "$tt" &&
        [ "$(cat "$state/launch.target")" = "$tb $tn $ta $ti $tt" ] ||
        fail visible_target_shape
    sleep 1
    live "$child_pid" "$child_start" || fail child_died_before_refusal
    [ "$rc" -eq 2 ] && [ -f "$state/launch.target" ] &&
        [ ! -e "$state/publish.done" ] && [ ! -L "$state/publish.done" ] &&
        [ ! -e "$state/child.rtt.target.ready" ] &&
        [ ! -L "$state/child.rtt.target.ready" ] &&
        [ ! -e "$state/launch.0.intent" ] && [ ! -L "$state/launch.0.intent" ] &&
        [ ! -e "$state/child.0.owner" ] && [ ! -L "$state/child.0.owner" ] &&
        [ ! -s "$out/child.out" ] || fail visible_gate
    write_stop_locked
    child_refused
    :;;
stop-after-link)
    prepare
    marker=/tmp/wmesh-rtt-preopen-vm-yield-after-link-$nonce
    : > "$marker"; chmod 0600 "$marker"
    publish & pub_pid=$!; pub_start=$(start_of "$pub_pid") || fail pub_start
    i=0
    until [ -f "$state/vm.pause.yield-after-link.entered" ]; do
        i=$((i+1)); [ "$i" -le 8 ] || fail after_link_pause
        sleep 1
    done
    live "$pub_pid" "$pub_start" && live "$child_pid" "$child_start" &&
        [ -f "$state/launch.target" ] && [ ! -e "$state/publish.done" ] ||
        fail after_link_state
    write_stop_locked
    rm "$marker" || fail after_link_release
    wait "$pub_pid" && fail unexpected_publish || rc=$?
    printf '%s\n' "$rc" > "$out/publish.rc"
    [ "$rc" -eq 2 ] && [ -f "$state/launch.target" ] &&
        [ ! -e "$state/publish.done" ] &&
        [ ! -e "$state/child.rtt.target.ready" ] || fail after_link_false_done
    child_refused
    :;;
lock-swap)
    prepare
    marker=/tmp/wmesh-rtt-preopen-vm-after-temp-$nonce
    : > "$marker"; chmod 0600 "$marker"
    publish & pub_pid=$!; pub_start=$(start_of "$pub_pid") || fail pub_start
    i=0
    until [ -f "$state/vm.pause.after-temp.entered" ]; do
        i=$((i+1)); [ "$i" -le 8 ] || fail pause
        sleep 1
    done
    live "$pub_pid" "$pub_start" || fail pub_changed
    [ -f "$state/vm.child.held" ] &&
        live "$child_pid" "$child_start" || fail child_changed_before_swap
    mv "$state/tx.lock" "$state/tx.lock.old" || fail lock_move
    : > "$state/tx.lock"; chmod 0600 "$state/tx.lock"
    rm "$marker" || fail pause_release
    wait "$pub_pid" && fail unexpected_publish || rc=$?
    rm "$hold_child" || fail child_release
    printf '%s\n' "$rc" > "$out/publish.rc"
    [ "$rc" -eq 2 ] && [ ! -e "$state/launch.target" ] &&
        [ ! -e "$state/publish.done" ] && [ ! -s "$out/child.out" ] || fail swap_gate
    child_refused
    :;;
stop-first)
    write_stop_locked
    prepare
    if publish; then fail unexpected_publish; else rc=$?; fi
    printf '%s\n' "$rc" > "$out/publish.rc"
    [ "$rc" -eq 2 ] && [ ! -e "$state/launch.target" ] &&
        [ ! -e "$state/publish.done" ] && [ ! -s "$out/child.out" ] || fail stop_gate
    child_refused
    :;;
owner-death)
    prepare
    live "$txn_pid" "$txn_start" || fail txn_changed
    kill -KILL "$txn_pid" || fail txn_kill
    i=0
    until gone "$txn_pid" "$txn_start"; do
        i=$((i+1)); [ "$i" -le 5 ] || fail txn_exit
        sleep 1
    done
    if publish; then fail unexpected_publish; else rc=$?; fi
    printf '%s\n' "$rc" > "$out/publish.rc"
    [ "$rc" -eq 2 ] && [ ! -e "$state/launch.target" ] &&
        [ ! -e "$state/publish.done" ] && [ ! -s "$out/child.out" ] || fail owner_gate
    write_stop_locked
    child_refused
    :;;
preopen-timeout)
    # No prepare/approval/target. The child must exit nonzero with no output.
    child_refused
    [ ! -e "$state/launch.target" ] &&
        [ ! -e "$state/publish.done" ] && [ ! -e "$state/child.rtt.target.ready" ] &&
        [ ! -s "$out/child.out" ] || fail timeout_gate
    :;;
withheld-readback)
    # VM surrogate only: host never receives the socket receipt or prepares
    # a target. Actual localhost SSH caller loss is a separate transport gate.
    sleep 4
    live "$child_pid" "$child_start" &&
        [ ! -e "$state/launch.prepare" ] && [ ! -e "$state/launch.target" ] &&
        [ ! -s "$out/child.out" ] || fail readback_no_replay
    write_stop_locked
    child_refused
    :;;
esac
case_complete=1

#!/bin/sh
# SOURCE ONLY. One no-fault 20s eth5 capture; never auto-start this service.
set -eu
set +x
umask 077

action=${1:-status}
stage=/tmp/wmesh-third-eth5-observer-stage
state=/tmp/run/wmesh-third-eth5-observer
observer=$stage/t2-eth5-endpoint-observer
init=$stage/wmesh-third-eth5-observer-watch
service=wmesh-third-eth5-observer-watch
expected_sha=a7009528360792d6e0a161080a6cad960cd03c7244e429f2d239d7efb8eafea9
boot=$(cat /proc/sys/kernel/random/boot_id)

fail() { echo "eth5_observer_error=$1" >&2; exit 1; }
num() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
mono() { x=$(awk '{split($1,a,".");print a[1]}' /proc/uptime) || return 1; num "$x"; echo "$x"; }
proc_field() {
    [ -r "/proc/$1/stat" ] || return 1
    line=$(cat "/proc/$1/stat") || return 1
    case "$line" in "$1 "*') '*) :;; *) return 1;; esac
    tail=${line##*) }
    set -- $tail
    [ "$#" -ge 20 ] || return 1
    state_code=$1
    shift 19
    num "$1" || return 1
    printf '%s %s\n' "$state_code" "$1"
}
alive() {
    num "$1" && num "$2" || return 1
    pair=$(proc_field "$1") || return 1
    read -r code start <<EOF
$pair
EOF
    [ "$start" = "$2" ] && [ "$code" != Z ] && [ "$code" != X ] &&
        kill -0 "$1" 2>/dev/null
}
owned() {
    [ -d "$state" ] && [ ! -L "$state" ] &&
    [ "$(stat -c '%u:%a' "$state")" = 0:700 ] &&
    [ -f "$state/boot" ] && [ ! -L "$state/boot" ] &&
    [ "$(cat "$state/boot")" = "$boot" ] || fail state_identity
}
file_owned() {
    [ -f "$1" ] && [ ! -L "$1" ] &&
    [ "$(stat -c '%u:%a' "$1")" = "0:$2" ] || return 1
}
receipt() {
    file_owned "$state/child.owner" 600 || return 1
    read -r cp cs < "$state/child.owner" || return 1
    num "$cp" && num "$cs"
}
child_gone() {
    receipt || return 1
    [ -e "/proc/$cp" ] || return 0
    pair=$(proc_field "$cp") || return 1
    read -r code start <<EOF
$pair
EOF
    [ "$start" != "$cs" ] || [ "$code" = Z ] || [ "$code" = X ]
}
exact_gone() {
    num "$1" && num "$2" || return 1
    [ -e "/proc/$1" ] || return 0
    pair=$(proc_field "$1") || return 1
    read -r code start <<EOF
$pair
EOF
    [ "$start" != "$2" ] || [ "$code" = Z ] || [ "$code" = X ]
}
identity_ok() {
    [ "$(cat /sys/class/net/eth5/ifindex)" = "$(cat "$state/ifindex")" ] &&
    [ "$(cat /sys/class/net/eth5/carrier)" = 1 ] &&
    [ ! -e /sys/class/net/eth5/master ] || return 1
    addr_output=$(ip -4 -o addr show dev eth5) || return 1
    printf '%s\n' "$addr_output" | grep -q ' inet 192\.168\.24\.245/24 '
}
binary_ok() {
    file_owned "$observer" 755 || return 1
    sum=$(sha256sum "$observer") || return 1
    [ "${sum%% *}" = "$expected_sha" ]
}
watch_registered() {
    listing=$(ubus -S call service list "{\"name\":\"$service\"}") || return 1
    running=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.running") || return 1
    pid=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.pid") || return 1
    cmd0=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[0]") || return 1
    cmd1=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[1]") || return 1
    cmd2=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[2]") || return 1
    read -r rb rp rs < "$state/watch.ready" || return 1
    [ "$running" = true ] && [ "$pid" = "$rp" ] &&
    [ "$cmd0" = /bin/sh ] && [ "$cmd1" = "$stage/guard.sh" ] &&
    [ "$cmd2" = watch ] && [ "$rb" = "$boot" ] && alive "$rp" "$rs"
}
preflight() {
    [ "$#" -eq 5 ] && [ "$boot" = "$5" ] || fail boot_changed_or_arguments
    num "$2" && num "$4" && [ "$4" -gt 0 ] &&
        [ "$4" -le 65535 ] || fail endpoint_port
    case "$3" in ''|.*|*.|*[!0-9.]*) fail endpoint_invalid;; esac
    [ ! -e "$state" ] && [ ! -L "$state" ] || fail prior_state
    existing=$(ubus -S call service list "{\"name\":\"$service\"}") || fail service_read
    [ "$existing" = '{}' ] || fail service_preexisting
    [ -d "$stage" ] && [ ! -L "$stage" ] &&
    [ "$(stat -c '%u:%a' "$stage")" = 0:700 ] || fail stage_identity
    file_owned "$stage/guard.sh" 755 && file_owned "$init" 755 &&
        binary_ok || fail stage_file_or_binary_hash
    [ ! -e /etc/rc.d/S*wmesh-third-eth5-observer-watch ] || fail autostart_enabled
    [ ! -e /sys/class/net/eth5/master ] &&
        [ "$(cat /sys/class/net/eth5/carrier)" = 1 ] &&
        [ "$(cat /sys/class/net/eth5/ifindex)" = "$2" ] || fail eth5_identity
    addr=$(ip -4 -o addr show dev eth5) || fail eth5_addr_read
    printf '%s\n' "$addr" | grep -q ' inet 192\.168\.24\.245/24 ' || fail eth5_addr
    # This is a no-fault observation. Root wired rescue must be proven by
    # the off-device controller before arm and again after disarm.
}
stop_child() {
    [ -f "$state/launch.intent" ] || return 0
    # Never mark terminal if a child may still publish a late receipt.
    receipt || return 1
    child_gone && { wait "$cp" 2>/dev/null || :; return 0; }
    # An unreadable /proc entry cannot be interpreted as a vanished child.
    pair=$(proc_field "$cp") || return 1
    read -r code start <<EOF
$pair
EOF
    [ "$start" = "$cs" ] || return 1
    if [ "$code" != Z ] && [ "$code" != X ]; then
        kill -TERM "$cp" 2>/dev/null || :
        sleep 1
        if alive "$cp" "$cs"; then kill -KILL "$cp" 2>/dev/null || :; fi
        sleep 1
    fi
    child_gone || return 1
    # Reap only if this watcher launched the child; a respawned watcher
    # gets a harmless wait error after the old child was reparented.
    wait "$cp" 2>/dev/null || :
    return 0
}
finish() {
    owned
    stop_child || return 1
    if [ -f "$state/launch.intent" ]; then
        child_gone || return 1
    fi
    # Deterministic VM-only pause at the terminal commit boundary. The
    # required root-owned sentinel/QEMU identity cannot be present on a T2.
    vm=/tmp/wmesh-disposable-vm-authorized
    pause=/tmp/wmesh-observer-vm-pause-before-terminal
    if [ -f "$vm" ] && [ ! -L "$vm" ] &&
       [ "$(stat -c '%u:%a' "$vm")" = 0:600 ] &&
       [ "$(cat "$vm")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] &&
       [ ! -e /sys/class/net/wmbhsta0 ] &&
       { cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null |
         tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; } &&
       [ -f "$pause" ]; then
        : > "$state/terminal.pause.entered"
        while [ -f "$pause" ]; do sleep 1; done
    fi
    rm -f "$state/active"
    rm -f "$state/quarantine"
    : > "$state/stopped"
}
watch() {
    owned
    pair=$(proc_field "$$") || fail watcher_identity
    read -r code start <<EOF
$pair
EOF
    printf '%s %s %s\n' "$boot" "$$" "$start" > "$state/watch.ready"
    deadline=$(cat "$state/deadline") || fail deadline_read
    num "$deadline" || fail deadline_invalid
    # A respawned watcher first drains the previous exact child, never
    # starts a second capture. A missing receipt stays quarantined.
    if [ -f "$state/launch.intent" ]; then
        : > "$state/quarantine"
        while ! finish; do sleep 1; done
    elif [ -f "$state/stop.request" ] || [ "$(mono)" -ge "$deadline" ]; then
        finish || fail finish_failed
    else
        binary_ok && identity_ok || fail prelaunch_identity
        : > "$state/launch.intent"
        # Child publishes its own PID/starttime before exec, and rechecks
        # the deadline/stop marker. No output or CPU without the receipt.
        sh -c '
            owner=$1; deadline_file=$2; stop_file=$3; shift 3
            # VM-only interleaving hook; unavailable on T2 hardware.
            vm=/tmp/wmesh-disposable-vm-authorized
            pause=/tmp/wmesh-observer-vm-pause-before-receipt
            if [ -f "$vm" ] && [ ! -L "$vm" ] &&
               [ "$(stat -c "%u:%a" "$vm")" = 0:600 ] &&
               [ "$(cat "$vm")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] &&
               [ ! -e /sys/class/net/wmbhsta0 ] &&
               { cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null |
                 tr "\000" "\n" | grep -Eiq "qemu|linux,dummy-virt"; }; then
                while [ -f "$pause" ]; do sleep 1; done
            fi
            p=$$; s=$(awk "{print \$22}" "/proc/$p/stat") || exit 2
            case "$s" in ""|*[!0-9]*) exit 2;; esac
            printf "%s %s\n" "$p" "$s" > "$owner" || exit 2
            now=$(awk "{split(\$1,a,\".\");print a[1]}" /proc/uptime) || exit 2
            [ "$now" -lt "$(cat "$deadline_file")" ] &&
                [ ! -e "$stop_file" ] || exit 2
            ulimit -t 3 || exit 2
            ulimit -f 256 || exit 2
            exec "$@"
        ' _ "$state/child.owner" "$state/deadline" "$state/stop.request" \
            "$observer" "$boot" "$(cat "$state/ifindex")" \
            192.168.24.245 "$(cat "$state/endpoint")" \
            "$(cat "$state/port")" > "$state/capture.csv" \
            2> "$state/capture.err" &
    fi
    while [ "$(mono)" -lt "$deadline" ] && [ ! -f "$state/stop.request" ]; do
        sleep 1
    done
    : > "$state/stop.request"
    while ! finish; do : > "$state/quarantine"; sleep 1; done
    rm -f "$state/quarantine"
    while :; do sleep 5; done
}

case "$action" in
preflight)
    [ "$#" -eq 5 ] || fail arguments
    preflight "$@"
    echo eth5_observer=preflight_ok;;
arm)
    [ "$#" -eq 5 ] || fail arguments
    [ "$0" = "$stage/guard.sh" ] || fail path_changed
    preflight "$@"
    ifindex=$2; endpoint=$3; port=$4; expected_boot=$5
    [ "$boot" = "$expected_boot" ] || fail boot_changed
    num "$ifindex" && num "$port" && [ "$port" -gt 0 ] &&
        [ "$port" -le 65535 ] || fail arguments
    case "$endpoint" in ''|.*|*.|*[!0-9.]*) fail endpoint_invalid;; esac
    old_ifs=$IFS; IFS=.; set -- $endpoint; IFS=$old_ifs
    [ "$#" -eq 4 ] || fail endpoint_invalid
    for octet do num "$octet" && [ "$octet" -le 255 ] || fail endpoint_invalid; done
    mkdir -m 0700 "$state" || fail state_create
    printf '%s\n' "$boot" > "$state/boot"
    printf '%s\n' "$ifindex" > "$state/ifindex"
    printf '%s\n' "$endpoint" > "$state/endpoint"
    printf '%s\n' "$port" > "$state/port"
    printf '%s\n' "$(($(mono)+27))" > "$state/deadline"
    : > "$state/active"
    "$init" start || fail watch_start
    i=0
    until watch_registered; do
        i=$((i+1)); [ "$i" -le 5 ] || fail watch_not_ready
        sleep 1
    done
    i=0
    until receipt && alive "$cp" "$cs" &&
          grep -q '^# ready=1 ' "$state/capture.csv" 2>/dev/null; do
        i=$((i+1)); [ "$i" -le 5 ] || fail observer_not_ready
        sleep 1
    done
    watch_registered || fail watcher_lost_during_start
    echo eth5_observer=armed;;
stop)
    owned
    : > "$state/stop.request"
    # The independent procd watcher performs exact child drain.
    i=0
    until [ -f "$state/stopped" ] && [ ! -e "$state/quarantine" ] && stop_child; do
        i=$((i+1)); [ "$i" -le 8 ] || fail stop_unverified
        sleep 1
    done
    echo eth5_observer=stopped;;
verify)
    owned
    [ -f "$state/stopped" ] && [ ! -f "$state/active" ] &&
        [ ! -e "$state/quarantine" ] &&
        stop_child || fail not_terminal
    echo eth5_observer=verified_stopped;;
disarm)
    owned
    [ -f "$state/stopped" ] && [ ! -f "$state/active" ] &&
        [ ! -e "$state/quarantine" ] &&
        stop_child || fail not_terminal
    read -r rb rp rs < "$state/watch.ready" || fail watcher_receipt
    [ "$rb" = "$boot" ] && num "$rp" && num "$rs" || fail watcher_receipt
    before=$(ubus -S call service list "{\"name\":\"$service\"}") || fail service_read
    if [ "$before" != '{}' ]; then
        watch_registered || fail watcher_not_owned
        "$init" stop || fail init_stop
    fi
    i=0
    until exact_gone "$rp" "$rs"; do
        i=$((i+1)); [ "$i" -le 8 ] || fail watcher_still_alive
        sleep 1
    done
    listing=$(ubus -S call service list "{\"name\":\"$service\"}") || fail service_read
    [ "$listing" = '{}' ] || fail service_still_registered
    read -r rb2 rp2 rs2 < "$state/watch.ready" || fail watcher_receipt
    [ "$rb2" = "$boot" ] && num "$rp2" && num "$rs2" || fail watcher_receipt
    exact_gone "$rp2" "$rs2" || fail respawned_watcher_alive
    # VM-only race hook: allow the fixture to add a quarantine marker after
    # the initial admission but before the final terminal decision.
    vm=/tmp/wmesh-disposable-vm-authorized
    pause=/tmp/wmesh-observer-vm-pause-before-disarm-final
    if [ -f "$vm" ] && [ ! -L "$vm" ] &&
       [ "$(stat -c '%u:%a' "$vm")" = 0:600 ] &&
       [ "$(cat "$vm")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] &&
       [ ! -e /sys/class/net/wmbhsta0 ] &&
       { cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null |
         tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; } &&
       [ -f "$pause" ]; then
        : > "$state/disarm.pause.entered"
        while [ -f "$pause" ]; do sleep 1; done
    fi
    [ -f "$state/stopped" ] && [ ! -e "$state/active" ] &&
        [ ! -e "$state/quarantine" ] && stop_child || fail terminal_changed
    # Retained state is the immutable capture and cleanup receipt.
    echo eth5_observer=disarmed;;
watch) watch;;
*) fail unknown_action;;
esac

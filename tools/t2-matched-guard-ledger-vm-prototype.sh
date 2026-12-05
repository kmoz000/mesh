#!/bin/sh
# Disposable OpenWrt/QEMU-only procd ledger prototype. No T2 use.
set -eu
umask 077
action=${1:-}; trial=${2:-}
case "$trial" in ''|*[!0-9a-f]*) exit 2;; esac
[ "${#trial}" -eq 32 ] || exit 2
state=/tmp/run/wmesh-pilot-ledger-vm-$trial
service=wmesh-pilot-ledger-vm-$trial
boot=$(cat /proc/sys/kernel/random/boot_id) || exit 2
sentinel=/tmp/wmesh-disposable-vm-authorized
[ -f "$sentinel" ] && [ ! -L "$sentinel" ] &&
    [ "$(stat -c '%u:%a' "$sentinel")" = 0:600 ] &&
    [ "$(cat "$sentinel")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] || exit 2
{ cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null |
  tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; } || exit 2
for dev in wmbhsta0 wmbhsta1 wmbh0 wmbh1 eth5; do [ ! -e "/sys/class/net/$dev" ] || exit 2; done
case "$(ip -4 -o addr show)" in *10.98.99.*|*10.99.99.*) exit 2;; esac

die() {
    if [ -d "$state" ] && [ ! -L "$state" ] && [ ! -L "$state/quarantine" ]; then
        : > "$state/quarantine"
    fi
    echo "ledger_vm_error=$1" >&2; exit 2
}
num() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
file_ok() {
    [ -f "$1" ] && [ ! -L "$1" ] &&
        [ "$(stat -c '%u:%a:%h' "$1" 9>&-)" = 0:600:1 ]
}
line_exact() {
    file_ok "$1" && [ "$(wc -l < "$1" 9>&-)" -eq 1 ] &&
        [ "$(wc -c < "$1" 9>&-)" -eq "$((${#2}+1))" ]
}
pair() {
    num "$1" && [ -e "/proc/$1" ] && [ -r "/proc/$1/stat" ] || return 1
    line=$(cat "/proc/$1/stat" 9>&-) || return 1
    case "$line" in "$1 "*') '*) :;; *) return 1;; esac
    tail=${line##*) }; set -- $tail
    [ "$#" -ge 20 ] && num "${20}" || return 1
    printf '%s %s\n' "$1" "${20}"
}
gone() {
    num "$1" && num "$2" || return 1
    [ -e "/proc/$1" ] || return 0
    value=$(pair "$1") || return 1
    read -r status start <<EOF
$value
EOF
    [ "$start" != "$2" ] || [ "$status" = Z ] || [ "$status" = X ]
}
lock_take() {
    [ -d "$state" ] && [ ! -L "$state" ] &&
        [ "$(stat -c '%u:%a' "$state")" = 0:700 ] &&
        [ ! -L "$state/tx.lock" ] || return 1
    exec 9> "$state/tx.lock" || return 1
    [ "$(stat -c '%u:%a' "$state/tx.lock" 9>&-)" = 0:600 ] || return 1
    i=0
    until flock -n 9; do i=$((i+1)); [ "$i" -le 3 ] || return 1; sleep 1 9>&-; done
}
lock_drop() { exec 9>&-; }
ledger_scan() {
    count=0; last_pid=; last_start=; last_line=
    for file in "$state"/watch.gen.*; do
        [ -e "$file" ] || [ -L "$file" ] || continue
        count=$((count+1)); suffix=$(printf '%06d' "$count")
        [ "$file" = "$state/watch.gen.$suffix" ] && file_ok "$file" || return 1
        IFS= read -r line < "$file" || return 1
        line_exact "$file" "$line" || return 1
        set -- $line
        [ "$#" -eq 5 ] && [ "$1" = "$boot" ] && [ "$2" = "$trial" ] &&
            [ "$3" = "$suffix" ] && num "$4" && num "$5" &&
            [ "$line" = "$1 $2 $3 $4 $5" ] || return 1
        last_pid=$4; last_start=$5; last_line=$line
    done
    if [ "$count" -gt 0 ]; then
        file_ok "$state/watch.initial" || return 1
        IFS= read -r initial < "$state/watch.initial" || return 1
        line_exact "$state/watch.initial" "$initial" || return 1
        IFS= read -r first < "$state/watch.gen.000001" || return 1
        [ "$initial" = "$first" ] || return 1
    fi
}
ready_highest() {
    ledger_scan && [ "$count" -gt 0 ] && file_ok "$state/watch.ready" || return 1
    IFS= read -r ready < "$state/watch.ready" || return 1
    line_exact "$state/watch.ready" "$ready" || return 1
    [ "$ready" = "$last_line" ] || return 1
    listing=$(ubus -S call service list "{\"name\":\"$service\"}" 9>&-) || return 1
    running=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.running" 9>&-) || return 1
    pid=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.pid" 9>&-) || return 1
    cmd0=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[0]" 9>&-) || return 1
    cmd1=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[1]" 9>&-) || return 1
    cmd2=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[2]" 9>&-) || return 1
    cmd3=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[3]" 9>&-) || return 1
    [ "$running" = true ] && [ "$pid" = "$last_pid" ] || return 1
    [ "$cmd0" = /bin/sh ] && [ "$cmd1" = "$0" ] &&
        [ "$cmd2" = watch ] && [ "$cmd3" = "$trial" ] || return 1
    value=$(pair "$pid") || return 1
    read -r status start <<EOF
$value
EOF
    [ "$start" = "$last_start" ] && [ "$status" != Z ] && [ "$status" != X ]
}
exclusive_line() {
    [ ! -e "$1" ] && [ ! -L "$1" ] || return 1
    set -C
    printf '%s\n' "$2" > "$1" || return 1
    set +C
    line_exact "$1" "$2" && [ "$(cat "$1" 9>&-)" = "$2" ]
}

case "$action" in
init)
    [ ! -e "$state" ] && [ ! -L "$state" ] || die prior_state
    mkdir -m 0700 "$state" || die state_create
    printf '%s\n' "$boot" > "$state/boot"
    printf '%s\n' "$trial" > "$state/nonce"
    : > "$state/active"
    echo ledger_vm=initialized;;
watch)
    lock_take || die registration_lock
    if [ -e "$state/watch.freeze" ] || [ -L "$state/watch.freeze" ] ||
       [ -e "$state/stop.request" ] || [ -L "$state/stop.request" ] ||
       [ -e "$state/disarmed" ] || [ -L "$state/disarmed" ]; then
        lock_drop; exit 0
    fi
    ledger_scan || die ledger_invalid
    if [ "$count" -gt 0 ]; then gone "$last_pid" "$last_start" || die prior_watcher_live; fi
    value=$(pair "$$") || die self_proc
    read -r status start <<EOF
$value
EOF
    [ "$status" != Z ] && [ "$status" != X ] || die self_dead
    if [ -e /tmp/wmesh-pilot-ledger-vm-pause-before-gen ]; then
        : > "$state/pause-before-gen.entered"
        while [ -e /tmp/wmesh-pilot-ledger-vm-pause-before-gen ]; do sleep 1 9>&-; done
    fi
    next=$((count+1)); suffix=$(printf '%06d' "$next")
    line="$boot $trial $suffix $$ $start"
    exclusive_line "$state/watch.gen.$suffix" "$line" || die ledger_commit
    if [ "$next" -eq 1 ]; then exclusive_line "$state/watch.initial" "$line" || die initial_commit; fi
    [ ! -L "$state/watch.ready" ] || die ready_symlink
    [ ! -e "$state/watch.ready" ] || file_ok "$state/watch.ready" || die ready_foreign
    printf '%s\n' "$line" > "$state/watch.ready" || die ready_commit
    line_exact "$state/watch.ready" "$line" || die ready_readback
    lock_drop
    while :; do sleep 1; done;;
launch)
    lock_take || die launch_lock
    [ ! -e "$state/watch.freeze" ] && [ ! -L "$state/watch.freeze" ] &&
        [ ! -e "$state/stop.request" ] && [ ! -L "$state/stop.request" ] &&
        [ ! -e "$state/disarmed" ] && [ ! -L "$state/disarmed" ] && [ -e "$state/active" ] &&
        [ ! -e "$state/active.closed" ] &&
        ready_highest || die launch_owner
    exclusive_line "$state/launch.intent" "$last_line" || die launch_intent
    lock_drop
    echo ledger_vm=launch_intent;;
stop)
    lock_take || die stop_lock
    [ ! -L "$state/stop.request" ] || die stop_symlink
    : > "$state/stop.request"
    [ -e "$state/active.closed" ] || exclusive_line "$state/active.closed" "$boot $trial" || die active_close
    [ ! -L "$state/active" ] || die active_symlink
    if [ -e "$state/active" ]; then rm "$state/active" 9>&- || die active_remove; fi
    [ ! -e "$state/active" ] && [ ! -L "$state/active" ] || die active_still_present
    lock_drop
    echo ledger_vm=stop_requested;;
disarm)
    lock_take || die disarm_lock
    [ -e "$state/stop.request" ] && [ ! -L "$state/stop.request" ] || die stop_missing
    [ -e "$state/watch.freeze" ] || exclusive_line "$state/watch.freeze" "$boot $trial" || die freeze_commit
    line_exact "$state/watch.freeze" "$boot $trial" || die freeze_readback
    if [ -e /tmp/wmesh-pilot-ledger-vm-pause-after-freeze ]; then
        : > "$state/pause-after-freeze.entered"
        while [ -e /tmp/wmesh-pilot-ledger-vm-pause-after-freeze ]; do sleep 1 9>&-; done
    fi
    ledger_scan || die ledger_invalid
    if [ "$count" -eq 0 ]; then
        [ ! -e "$state/watch.initial" ] && [ ! -L "$state/watch.initial" ] &&
            [ ! -e "$state/watch.ready" ] && [ ! -L "$state/watch.ready" ] &&
            [ ! -e "$state/launch.intent" ] && [ ! -L "$state/launch.intent" ] || die zero_generation_partial
        for path in "$state"/child.*.owner "$state"/launch.*.intent; do
            [ ! -e "$path" ] && [ ! -L "$path" ] || die zero_generation_partial
        done
    fi
    for file in "$state"/watch.gen.*; do
        [ -e "$file" ] || [ -L "$file" ] || continue
        IFS= read -r line < "$file" || die ledger_read
        set -- $line
        gone "$4" "$5" || die watcher_live
    done
    listing=$(ubus -S call service list "{\"name\":\"$service\"}" 9>&-) || die service_read
    [ "$listing" = '{}' ] && line_exact "$state/active.closed" "$boot $trial" &&
        [ ! -e "$state/active" ] && [ ! -L "$state/active" ] &&
        [ ! -e "$state/quarantine" ] && [ ! -L "$state/quarantine" ] || die terminal_state
    [ -e "$state/disarmed" ] || exclusive_line "$state/disarmed" "$boot $trial $count" || die disarm_commit
    line_exact "$state/disarmed" "$boot $trial $count" || die disarm_readback
    lock_drop
    echo ledger_vm=disarmed;;
*) exit 2;;
esac

#!/bin/sh
# SOURCE ONLY. Disposable one-shot dual routed flow; never enable at boot.
set -eu
set +x
umask 077

action=${1:-}
role=${2:-}
case "$role" in root|relay) :;; *) echo dualflow_error=role >&2; exit 1;; esac
stage=/tmp/wmesh-dualflow-$role-stage
state=/tmp/run/wmesh-dualflow-$role
service=wmesh-dualflow-$role-watch
helper=$stage/t2-dualflow-udp
init=$stage/$service
# Pinned production ARM64 artifact from hosted run 47539347151. This copy is
# isolated for review; the main-workspace guard remains inert.
expected_sha=12984c03cdccac0630966bacdb89a3bcae9bd6d5c774c0ee915b68f6edfffc85
boot=$(cat /proc/sys/kernel/random/boot_id) || exit 1

fail() { echo "dualflow_error=$1" >&2; exit 1; }
num() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
hex32() {
    [ "${#1}" -eq 32 ] || return 1
    case "$1" in *[!0-9a-f]*) return 1;; esac
    return 0
}
mono() {
    v=$(awk '{split($1,a,".");print a[1]}' /proc/uptime) || return 1
    num "$v" && echo "$v"
}
file_owned() {
    [ -f "$1" ] && [ ! -L "$1" ] &&
        [ "$(stat -c '%u:%a' "$1")" = "0:$2" ]
}
lock_take() {
    [ ! -L "$state/tx.lock" ] || return 1
    exec 9> "$state/tx.lock" || return 1
    i=0
    until flock -n 9; do
        i=$((i+1)); [ "$i" -le 3 ] || { exec 9>&-; return 1; }
        sleep 1
    done
}
lock_drop() { exec 9>&-; }
vm_only() {
    vm=/tmp/wmesh-disposable-vm-authorized
    [ -f "$vm" ] && [ ! -L "$vm" ] &&
    [ "$(stat -c '%u:%a' "$vm")" = 0:600 ] &&
    [ "$(cat "$vm")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] &&
    { cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null |
      tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; }
}
proc_pair() {
    num "$1" && [ -r "/proc/$1/stat" ] || return 1
    line=$(cat "/proc/$1/stat") || return 1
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
owned() {
    [ -d "$state" ] && [ ! -L "$state" ] &&
    [ "$(stat -c '%u:%a' "$state")" = 0:700 ] &&
    file_owned "$state/boot" 600 &&
    [ "$(cat "$state/boot")" = "$boot" ] &&
    file_owned "$state/role" 600 &&
    [ "$(cat "$state/role")" = "$role" ] &&
    file_owned "$state/nonce" 600 &&
    hex32 "$(cat "$state/nonce")" || fail state_identity
}
binary_ok() {
    file_owned "$helper" 755 || return 1
    sum=$(sha256sum "$helper") || return 1
    [ "${sum%% *}" = "$expected_sha" ]
}
receipt() {
    band=$1
    file_owned "$state/child.$band.owner" 600 || return 1
    read -r cb cn cp cs < "$state/child.$band.owner" || return 1
    [ "$cb" = "$boot" ] && [ "$cn" = "$(cat "$state/nonce")" ] &&
        num "$cp" && num "$cs"
}
child_gone() {
    band=$1
    receipt "$band" || return 1
    exact_gone "$cp" "$cs"
}
children_gone() {
    for band in 5 6; do
        [ -e "$state/launch.$band.intent" ] || continue
        child_gone "$band" || return 1
    done
}
stop_children() {
    for band in 5 6; do
        [ -e "$state/launch.$band.intent" ] || continue
        receipt "$band" || return 1
        if child_gone "$band"; then
            wait "$cp" 2>/dev/null || :
            continue
        fi
        pair=$(proc_pair "$cp") || return 1
        read -r code start <<EOF
$pair
EOF
        [ "$start" = "$cs" ] || return 1
        kill -TERM "$cp" 2>/dev/null || :
        sleep 1
        if alive "$cp" "$cs"; then kill -KILL "$cp" 2>/dev/null || :; fi
        sleep 1
        child_gone "$band" || return 1
        wait "$cp" 2>/dev/null || :
    done
    children_gone
}
finish() {
    owned
    stop_children || return 1
    [ ! -e "$state/quarantine" ] || rm -f "$state/quarantine"
    rm -f "$state/active"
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
    listing=$(ubus -S call service list "{\"name\":\"$service\"}") || return 1
    running=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.running") || return 1
    pid=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.pid") || return 1
    cmd0=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[0]") || return 1
    cmd1=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[1]") || return 1
    cmd2=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[2]") || return 1
    cmd3=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[3]") || return 1
    read -r rb rn rp rs < "$state/watch.ready" || return 1
    [ "$rb" = "$boot" ] && [ "$rn" = "$(cat "$state/nonce")" ] &&
    [ "$running" = true ] && [ "$pid" = "$rp" ] &&
    [ "$cmd0" = /bin/sh ] && [ "$cmd1" = "$stage/guard.sh" ] &&
    [ "$cmd2" = watch ] && [ "$cmd3" = "$role" ] && alive "$rp" "$rs"
}
child_launch() {
    band=$1
    [ -e "$state/launch.$band.intent" ] || return 1
    ifindex=$(cat "$state/ifindex.$band") || return 1
    nonce=$(cat "$state/nonce") || return 1
    target=
    [ "$role" != root ] || target=$(cat "$state/launch.target") || return 1
    # A child writes its own exact identity before exec. A respawned watcher
    # never launches again; missing receipt stays quarantined for review.
    sh -c '
        owner=$1; deadline_file=$2; stop_file=$3; boot=$4; nonce=$5
        band=$6; vm_state=$7; shift 7
        vm=/tmp/wmesh-disposable-vm-authorized
        pause=/tmp/wmesh-dualflow-vm-pause-before-receipt
        if [ -f "$vm" ] && [ ! -L "$vm" ] &&
           [ "$(stat -c "%u:%a" "$vm")" = 0:600 ] &&
           [ "$(cat "$vm")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] &&
           { cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null |
             tr "\000" "\n" | grep -Eiq "qemu|linux,dummy-virt"; }; then
            [ ! -e "$pause" ] || : > "$vm_state/pause.$band.entered"
            while [ -e "$pause" ]; do sleep 1; done
        fi
        p=$$; line=$(cat "/proc/$p/stat") || exit 2
        case "$line" in "$p "*) :;; *) exit 2;; esac
        tail=${line##*) }
        [ "$tail" != "$line" ] || exit 2
        s=$(printf "%s\n" "$tail" | awk "NF >= 20 {print \$20}") || exit 2
        case "$s" in ""|*[!0-9]*) exit 2;; esac
        printf "%s %s %s %s\n" "$boot" "$nonce" "$p" "$s" > "$owner" || exit 2
        now=$(awk "{split(\$1,a,\".\");print a[1]}" /proc/uptime) || exit 2
        [ "$now" -lt "$(cat "$deadline_file")" ] &&
            [ ! -e "$stop_file" ] || exit 2
        ulimit -t 10 && ulimit -f 1024 || exit 2
        exec "$@"
    ' _ "$state/child.$band.owner" "$state/deadline" "$state/stop.request" \
        "$boot" "$nonce" "$band" "$state" \
        "$helper" "$( [ "$role" = root ] && echo tx || echo rx )" \
        "$band" "$nonce" "$ifindex" $target \
        > "$state/flow.$band.csv" 2> "$state/flow.$band.err" &
}
reserve_launch() {
    lock_take || return 1
    if [ ! -e "$state/active" ] || [ -e "$state/stop.request" ] ||
       [ -e "$state/stopped" ] || [ -e "$state/launch.5.intent" ] ||
       [ -e "$state/launch.6.intent" ] ||
       { [ "$role" = root ] && [ ! -e "$state/launch.target" ]; }; then
        lock_drop; return 1
    fi
    : > "$state/launch.5.intent"
    : > "$state/launch.6.intent"
    lock_drop
}
watch() {
    owned
    pair=$(proc_pair "$$") || fail watcher_identity
    read -r code start <<EOF
$pair
EOF
    pause=/tmp/wmesh-dualflow-vm-pause-before-initial
    if vm_only && [ -e "$pause" ]; then
        : > "$state/initial.pause.entered"
        while [ -e "$pause" ]; do sleep 1; done
    fi
    if [ ! -e "$state/watch.initial" ] && [ ! -L "$state/watch.initial" ]; then
        temp=$state/watch.initial.$$
        [ ! -e "$temp" ] && [ ! -L "$temp" ] || fail initial_temp_exists
        printf '%s %s %s %s\n' "$boot" "$(cat "$state/nonce")" "$$" "$start" > "$temp"
        if ! ln "$temp" "$state/watch.initial"; then
            file_owned "$state/watch.initial" 600 || fail initial_receipt_collision
        fi
        rm -f "$temp"
    fi
    file_owned "$state/watch.initial" 600 || fail initial_receipt
    read -r ib in ip is < "$state/watch.initial" || fail initial_receipt
    [ "$ib" = "$boot" ] && [ "$in" = "$(cat "$state/nonce")" ] &&
        num "$ip" && num "$is" || fail initial_receipt
    printf '%s %s %s %s\n' "$boot" "$(cat "$state/nonce")" "$$" "$start" > "$state/watch.ready"
    deadline=$(cat "$state/deadline") || fail deadline_read
    num "$deadline" || fail deadline_invalid
    if [ -e "$state/launch.5.intent" ] || [ -e "$state/launch.6.intent" ]; then
        : > "$state/quarantine"
        : > "$state/stop.request"
        while ! finish; do sleep 1; done
    elif [ ! -e "$state/stop.request" ] && [ "$(mono)" -lt "$deadline" ]; then
        if [ "$role" = root ]; then
            while [ ! -e "$state/launch.target" ] &&
                  [ ! -e "$state/stop.request" ] &&
                  [ "$(mono)" -lt "$deadline" ]; do sleep 1; done
        fi
        if [ ! -e "$state/stop.request" ] && [ "$(mono)" -lt "$deadline" ] &&
           { [ "$role" = relay ] || [ -e "$state/launch.target" ]; }; then
            binary_ok && identity_ok || {
                : > "$state/stop.request"
                fail prelaunch_identity
            }
            reserve_launch || fail launch_reservation
            child_launch 5 || fail launch_5
            child_launch 6 || fail launch_6
        fi
    fi
    while [ "$(mono)" -lt "$deadline" ] && [ ! -e "$state/stop.request" ]; do
        identity_ok || : > "$state/stop.request"
        sleep 1
    done
    : > "$state/stop.request"
    while ! finish; do : > "$state/quarantine"; sleep 1; done
    while :; do sleep 5; done
}
preflight() {
    [ "$#" -eq 6 ] && [ "$3" = "$boot" ] && hex32 "$4" &&
        num "$5" && num "$6" || fail arguments
    [ ! -e "$state" ] && [ ! -L "$state" ] || fail prior_state
    listing=$(ubus -S call service list "{\"name\":\"$service\"}") || fail service_read
    [ "$listing" = '{}' ] || fail service_preexisting
    [ -d "$stage" ] && [ ! -L "$stage" ] &&
        [ "$(stat -c '%u:%a' "$stage")" = 0:700 ] &&
        file_owned "$stage/guard.sh" 755 && file_owned "$init" 755 &&
        binary_ok || fail stage_identity_or_binary
    [ ! -e /etc/rc.d/S*"$service" ] || fail autostart_enabled
    for band in 5 6; do
        if [ "$role" = root ]; then dev=br-lan; else
            dev=wmbhsta1; [ "$band" != 6 ] || dev=wmbhsta0
        fi
        expected=$5; [ "$band" != 6 ] || expected=$6
        [ "$(cat "/sys/class/net/$dev/ifindex")" = "$expected" ] || fail ifindex
        [ "$role" = root ] || [ ! -e "/sys/class/net/$dev/master" ] || fail bridge
    done
}

case "$action" in
preflight)
    preflight "$@"
    echo dualflow=preflight_ok;;
arm)
    [ "$0" = "$stage/guard.sh" ] || fail path_changed
    preflight "$@"
    mkdir -m 0700 "$state" || fail state_create
    printf '%s\n' "$boot" > "$state/boot"
    printf '%s\n' "$role" > "$state/role"
    printf '%s\n' "$4" > "$state/nonce"
    printf '%s\n' "$5" > "$state/ifindex.5"
    printf '%s\n' "$6" > "$state/ifindex.6"
    printf '%s\n' "$(($(mono)+60))" > "$state/deadline"
    : > "$state/active"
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
        until receipt 5 && alive "$cp" "$cs" &&
              receipt 6 && alive "$cp" "$cs" &&
              grep -q '^# ready=1 role=rx flow=5 ' "$state/flow.5.csv" &&
              grep -q '^# ready=1 role=rx flow=6 ' "$state/flow.6.csv"; do
            i=$((i+1)); [ "$i" -le 6 ] || fail receivers_not_ready
            sleep 1
        done
    fi
    echo dualflow=armed;;
launch)
    [ "$role" = root ] && [ "$#" -eq 3 ] && num "$3" || fail arguments
    owned
    [ -e "$state/active" ] && [ ! -e "$state/stopped" ] &&
        [ ! -e "$state/stop.request" ] && [ ! -e "$state/launch.target" ] || fail terminal
    watch_registered && binary_ok && identity_ok || fail identity
    now=$($helper clock) || fail clock_read
    num "$now" && [ "$3" -ge "$((now+250000000))" ] &&
        [ "$3" -le "$((now+10000000000))" ] || fail target_out_of_range
    lock_take || fail launch_lock
    if [ ! -e "$state/active" ] || [ -e "$state/stop.request" ] ||
       [ -e "$state/stopped" ] || [ -e "$state/launch.target" ] ||
       [ -e "$state/launch.5.intent" ] || [ -e "$state/launch.6.intent" ]; then
        lock_drop; fail launch_raced_stop
    fi
    printf '%s\n' "$3" > "$state/launch.target" || fail target_commit
    lock_drop
    i=0
    until receipt 5 && alive "$cp" "$cs" &&
          receipt 6 && alive "$cp" "$cs" &&
          grep -q '^# ready=1 role=tx flow=5 ' "$state/flow.5.csv" &&
          grep -q '^# ready=1 role=tx flow=6 ' "$state/flow.6.csv"; do
        i=$((i+1)); [ "$i" -le 4 ] || fail senders_not_ready
        sleep 1
    done
    watch_registered || fail watcher_changed
    pause=/tmp/wmesh-dualflow-vm-pause-before-launch-final
    if vm_only && [ -e "$pause" ]; then
        : > "$state/launch.final.pause.entered"
        while [ -e "$pause" ]; do sleep 1; done
    fi
    lock_take || fail launch_final_lock
    if [ ! -e "$state/active" ] || [ -e "$state/stop.request" ] ||
       [ -e "$state/stopped" ]; then
        lock_drop; fail launch_raced_stop
    fi
    echo dualflow=launched
    lock_drop;;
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
    echo dualflow=stopped;;
verify)
    owned
    [ -e "$state/stopped" ] && [ ! -e "$state/active" ] &&
        [ ! -e "$state/quarantine" ] && children_gone || fail not_terminal
    echo dualflow=verified_stopped;;
disarm)
    owned
    [ -e "$state/stopped" ] && [ ! -e "$state/active" ] &&
        [ ! -e "$state/quarantine" ] && children_gone || fail not_terminal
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
    read -r rb2 rn2 rp2 rs2 < "$state/watch.ready" || fail watcher_receipt
    [ "$rb2" = "$boot" ] && [ "$rn2" = "$(cat "$state/nonce")" ] &&
        exact_gone "$rp2" "$rs2" || fail respawned_watcher_alive
    printf '%s %s %s %s\n' "$rb2" "$rn2" "$rp2" "$rs2" > "$state/watch.post-stop"
    [ -e "$state/stopped" ] && [ ! -e "$state/active" ] &&
        [ ! -e "$state/quarantine" ] && children_gone || fail terminal_changed
    echo dualflow=disarmed;;
watch) watch;;
*) fail action;;
esac

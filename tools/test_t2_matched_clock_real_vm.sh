#!/bin/sh
# Disposable OpenWrt QEMU only; actual archived clocks, no probe argv.
set -eu
set +x
umask 077
[ "$#" -eq 5 ] || exit 2
leaf=$1; udp=$2; rtt=$3; guard=$4; init_template=$5
fail() { echo "clock_real_vm_error=$1" >&2; exit 2; }
num() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
sentinel=/tmp/wmesh-disposable-vm-authorized
[ "$(id -u)" = 0 ] && grep -qi openwrt /etc/os-release || fail vm_os
[ -f "$sentinel" ] && [ ! -L "$sentinel" ] || fail sentinel
listing=$(ls -ldn "$sentinel") || fail sentinel
set -- $listing
[ "$1" = -rw------- ] && [ "$3" = 0 ] && [ "$4" = 0 ] || fail sentinel_mode
[ "$(cat "$sentinel")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] || fail sentinel_text
{ cat /proc/device-tree/model /proc/device-tree/compatible 2>/dev/null | tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; } || fail vm_model
ls /sys/bus/virtio/devices/virtio* >/dev/null 2>&1 || fail virtio
for iface in wmbhsta0 wmbhsta1 wmbh0 wmbh1 eth5; do [ ! -e "/sys/class/net/$iface" ] || fail t2_interface; done
check_sha() { digest=$(sha256sum "$1") || fail input_hash; [ "${digest%% *}" = "$2" ] || fail input_hash; }
check_sha "$leaf" 156d1f5b86b344b7295babf0e0bcb386434911b70acf414d2df367df7e89d946
check_sha "$udp" adfa144d027adeac886eeac2d877bf39a0133db883cb13c3983676dd30505e84
check_sha "$rtt" f10863d0e3d9abd24e4124c3fc59328aec795627d0c582f6294a562b624c8f3b
check_sha "$guard" 4a9c2b498e4e22d02a0f83ead67eff6f9a2bd10acce9c99b84e6c1ed15bb8c29
check_sha "$init_template" beb1da17d70c7cab18339af630d5e7ed9f1b7b5cffe75363df228b4f7463a191
boot=$(cat /proc/sys/kernel/random/boot_id) || fail boot
ip link show > /tmp/clock-real-links.before || fail link_before
ip -4 route show > /tmp/clock-real-routes.before || fail route_before
ip rule show > /tmp/clock-real-rules.before || fail rule_before
cat /proc/net/udp > /tmp/clock-real-udp.before || fail udp_before
echo vm_guard=passed
proc_pair() {
    case "$1" in ''|*[!0-9]*) return 1;; esac
    raw=$(cat "/proc/$1/stat") || return 1
    rest=${raw##*) }; set -- $rest
    [ "$#" -ge 20 ] || return 1
    state=$1; shift 19
    num "$1" && printf '%s %s\n' "$state" "$1"
}
live() { expected=$2; pair=$(proc_pair "$1") || return 1; set -- $pair; [ "$2" = "$expected" ] && [ "$1" != Z ] && [ "$1" != X ]; }
gone() { expected=$2; [ ! -e "/proc/$1" ] && return 0; pair=$(proc_pair "$1") || return 1; set -- $pair; [ "$2" != "$expected" ] || [ "$1" = Z ] || [ "$1" = X ]; }
wait_file() { file=$1; n=0; while [ ! -s "$file" ] && [ "$n" -lt 8 ]; do n=$((n+1)); sleep 1; done; [ -s "$file" ]; }
service_absent() { listing=$(ubus -S call service list "{\"name\":\"$service\"}") || return 1; [ "$listing" = '{}' ]; }
service_pid() {
    listing=$(ubus -S call service list "{\"name\":\"$service\"}") || return 1
    running=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.running") || return 1
    pid=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.pid") || return 1
    cmd0=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[0]") || return 1
    cmd1=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[1]") || return 1
    cmd2=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[2]") || return 1
    cmd3=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[3]") || return 1
    cmd4=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[4]") || return 1
    [ "$running" = true ] && num "$pid" && [ "$cmd0" = /bin/sh ] &&
        [ "$cmd1" = "$stage/guardian.sh" ] && [ "$cmd2" = watch ] &&
        [ "$cmd4" = "$nonce" ] || return 1
    case "$cmd3" in root|relay) :;; *) return 1;; esac
}
watch_id() { read -r wb wn wp ws < "$stage/watch.ready" || return 1; [ "$wb" = "$boot" ] && [ "$wn" = "$nonce" ] && num "$wp" && num "$ws"; }
child_id() { read -r cb cn cp cs < "$stage/child.$1.owner" || return 1; [ "$cb" = "$boot" ] && [ "$cn" = "$nonce" ] && num "$cp" && num "$cs"; }
setup() {
    role=$1; nonce=$(printf '%032d' "$2"); seconds=${3:-40}
    stage=/tmp/wmesh-matched-clock-abi-$nonce; service=wmesh-clock-abi-vm-$nonce
    [ ! -e "$stage" ] && [ ! -L "$stage" ] || fail stage_collision
    mkdir -m 700 "$stage" || fail mkdir
    cp "$leaf" "$stage/leaf"; cp "$udp" "$stage/udp-clock"; cp "$rtt" "$stage/icmp-rtt"
    cp "$guard" "$stage/guardian.sh"
    sed -e "s/@NONCE@/$nonce/g" -e "s/@ROLE@/$role/g" "$init_template" > "$stage/$service"
    chmod 700 "$stage/leaf" "$stage/udp-clock" "$stage/icmp-rtt" "$stage/guardian.sh" "$stage/$service"
    awk -v d="$seconds" '{split($1,a,".");print a[1]+d}' /proc/uptime > "$stage/deadline"
}
start() {
    "$stage/$service" start || fail procd_start
    wait_file "$stage/watch.ready" || fail ready_timeout
    watch_id && live "$wp" "$ws" || fail ready_identity
    "$stage/guardian.sh" ready "$role" "$nonce" || fail ready_contract
    [ -s "$stage/service.owned" ] || fail service_receipt
}
stop_disarm() {
    "$stage/guardian.sh" stop "$role" "$nonce" || fail stop
    wait_file "$stage/stopped" || fail stopped_timeout
    watch_id && live "$wp" "$ws" || fail stopped_watcher_identity
    "$stage/guardian.sh" disarm "$role" "$nonce" || fail disarm
    [ -f "$stage/disarmed" ] && service_absent && gone "$wp" "$ws" || fail terminal
}
positive() {
    setup "$1" "$2"
    start
    wait_file "$stage/complete" || fail complete_timeout
    "$stage/guardian.sh" verify "$role" "$nonce" || fail verify
    [ "$role" = root ] && labels='root-udp root-rtt' || labels='relay-udp relay-rtt'
    for label in $labels; do
        child_id "$label" && gone "$cp" "$cs" || fail child_terminal
        [ "$(cat "$stage/child.$label.exit")" = 0 ] || fail child_exit
        value=$(cat "$stage/child.$label.stdout") || fail clock_read
        num "$value" && [ "$value" -gt 0 ] || fail clock_shape
    done
    stop_disarm
}
all_terminal() {
    for suffix in 11 12 13 14 15 16 17; do
        candidate=/tmp/wmesh-matched-clock-abi-$(printf '%032d' "$suffix")
        [ -d "$candidate" ] || continue
        stage=$candidate; nonce=${candidate##*-}; service=wmesh-clock-abi-vm-$nonce
        service_absent || return 1
        if [ -f "$stage/watch.ready" ]; then
            watch_id && gone "$wp" "$ws" || return 1
        fi
        for owner in "$stage"/child.*.owner; do
            [ -e "$owner" ] || continue
            label=${owner##*/child.}; label=${label%.owner}
            child_id "$label" && gone "$cp" "$cs" || return 1
        done
        for intent in "$stage"/launch.*.intent; do
            [ -e "$intent" ] || continue
            label=${intent##*/launch.}; label=${label%.intent}
            [ -s "$stage/child.$label.owner" ] || return 1
        done
        case "$nonce" in
            *11|*12|*13|*14) [ -f "$stage/disarmed" ] && [ ! -e "$stage/quarantine" ] || return 1;;
            *15|*16|*17) [ -f "$stage/quarantine" ] && [ ! -e "$stage/disarmed" ] || return 1;;
        esac
    done
}
failure_cleanup() {
    for suffix in 11 12 13 14 15 16 17; do
        candidate=/tmp/wmesh-matched-clock-abi-$(printf '%032d' "$suffix")
        [ -d "$candidate" ] || continue
        stage=$candidate; nonce=${candidate##*-}; service=wmesh-clock-abi-vm-$nonce
        ubus -S call service list "{\"name\":\"$service\"}" > "$stage/failure-service.json" 2> "$stage/failure-service.stderr" || :
        : > "$stage/failure-processes.txt"
        for receipt_file in "$stage/watch.ready" "$stage"/child.*.owner; do
            [ -f "$receipt_file" ] || continue
            printf 'receipt=%s ' "${receipt_file##*/}" >> "$stage/failure-processes.txt"
            cat "$receipt_file" >> "$stage/failure-processes.txt" || :
            read -r rb rn rp rs < "$receipt_file" || continue
            if num "$rp" && num "$rs"; then
                printf 'proc=' >> "$stage/failure-processes.txt"
                proc_pair "$rp" >> "$stage/failure-processes.txt" 2>&1 || printf 'unreadable\n' >> "$stage/failure-processes.txt"
            fi
        done
        if [ -f "$stage/watch.ready" ] && watch_id && service_pid &&
           [ "$pid" = "$wp" ] && live "$wp" "$ws" ]; then
            "$stage/$service" stop > "$stage/failure-stop.stdout" 2> "$stage/failure-stop.stderr" &
            stop_pid=$!
            printf '%s\n' "$stop_pid" > "$stage/failure-stop.pid"
            if [ -e "/proc/$stop_pid" ]; then
                stop_pair=$(proc_pair "$stop_pid")
                if [ -n "$stop_pair" ]; then
                    set -- $stop_pair; stop_start=$2; n=0
                    until gone "$stop_pid" "$stop_start"; do
                        [ "$n" -lt 5 ] || break
                        n=$((n+1)); sleep 1
                    done
                    if gone "$stop_pid" "$stop_start"; then
                        wait "$stop_pid"; printf '%s\n' "$?" > "$stage/failure-stop.exit"
                    else
                        [ -e "$stage/quarantine" ] || printf 'stop_timeout\n' > "$stage/quarantine"
                    fi
                else
                    [ -e "$stage/quarantine" ] || printf 'stop_proc_unreadable\n' > "$stage/quarantine"
                fi
            else
                wait "$stop_pid"; printf '%s\n' "$?" > "$stage/failure-stop.exit"
            fi
        fi
        ubus -S call service list "{\"name\":\"$service\"}" > "$stage/failure-terminal-service.json" 2> "$stage/failure-terminal-service.stderr" || :
        if ! service_absent; then
            [ -e "$stage/quarantine" ] || printf 'unresolved_service\n' > "$stage/quarantine"
        fi
        if [ -f "$stage/watch.ready" ] && watch_id && ! gone "$wp" "$ws"; then
            [ -e "$stage/quarantine" ] || printf 'unresolved_watcher\n' > "$stage/quarantine"
        fi
        for owner in "$stage"/child.*.owner; do
            [ -e "$owner" ] || continue
            label=${owner##*/child.}; label=${label%.owner}
            if ! child_id "$label" || ! gone "$cp" "$cs"; then
                [ -e "$stage/quarantine" ] || printf 'unresolved_child\n' > "$stage/quarantine"
            fi
        done
        for intent in "$stage"/launch.*.intent; do
            [ -e "$intent" ] || continue
            label=${intent##*/launch.}; label=${label%.intent}
            if [ ! -s "$stage/child.$label.owner" ]; then
                [ -e "$stage/quarantine" ] || printf 'missing_child_receipt\n' > "$stage/quarantine"
                printf 'unreceipted_intent=%s\n' "$label" >> "$stage/failure-processes.txt"
            fi
        done
    done
}
on_exit() {
    rc=$1; trap - EXIT; set +e
    if [ "$rc" -eq 0 ]; then
        all_terminal || { failure_cleanup; exit 2; }
        exit 0
    fi
    failure_cleanup
    exit "$rc"
}
trap 'on_exit $?' EXIT
positive root 11
echo root_real_clocks=passed
positive relay 12
echo relay_real_clocks=passed
setup root 13
: > "$stage/pause.root-udp"
start
"$stage/guardian.sh" stop root "$nonce" || fail stop_before_first
wait_file "$stage/stopped" || fail stop_before_first_terminal
[ ! -e "$stage/launch.root-udp.intent" ] || fail stop_before_first_fork
"$stage/guardian.sh" disarm root "$nonce" || fail stop_before_first_disarm
service_absent || fail stop_before_first_service
echo stop_before_first=passed
setup root 14
: > "$stage/pause.root-rtt"
start
wait_file "$stage/child.root-udp.exit" || fail first_clock
"$stage/guardian.sh" stop root "$nonce" || fail stop_between
wait_file "$stage/stopped" || fail stop_between_terminal
[ ! -e "$stage/launch.root-rtt.intent" ] || fail stop_between_fork
"$stage/guardian.sh" disarm root "$nonce" || fail stop_between_disarm
service_absent || fail stop_between_service
echo stop_between=passed
setup root 15
: > "$stage/pause.owner.root-udp"
start
wait_file "$stage/child.root-udp.owner" || fail owner_wait
watch_id && live "$wp" "$ws" && child_id root-udp && live "$cp" "$cs" || fail owner_wait_identity
kill -KILL "$wp" || fail watcher_kill
n=0
until gone "$wp" "$ws" && gone "$cp" "$cs"; do [ "$n" -lt 5 ] || fail watcher_kill_terminal; n=$((n+1)); sleep 1; done
if "$stage/guardian.sh" disarm root "$nonce" > "$stage/rejected-disarm.out" 2>&1; then fail watcher_kill_false_disarm; fi
[ -e "$stage/quarantine" ] && [ ! -e "$stage/disarmed" ] || fail watcher_kill_false_terminal
"$stage/$service" stop || fail watcher_kill_service_stop
service_absent || fail watcher_kill_service_absent
echo watcher_kill_owner_wait=passed
setup root 16 12
: > "$stage/pause.root-udp"
start
"$stage/guardian.sh" stop root "$nonce" || fail stop_for_timeout
wait_file "$stage/stopped" || fail stopped_for_timeout
watch_id || fail timeout_identity
n=0
until gone "$wp" "$ws"; do [ "$n" -lt 14 ] || fail timeout_wait; n=$((n+1)); sleep 1; done
if "$stage/guardian.sh" disarm root "$nonce" > "$stage/timeout-disarm.out" 2>&1; then fail timeout_false_disarm; fi
[ -e "$stage/quarantine" ] && [ ! -e "$stage/disarmed" ] || fail timeout_quarantine
"$stage/$service" stop || fail timeout_service_stop
service_absent || fail timeout_service_absent
echo stopped_watcher_timeout=passed
setup root 17
start
wait_file "$stage/complete" || fail replacement_complete
"$stage/guardian.sh" stop root "$nonce" || fail replacement_stop
wait_file "$stage/stopped" || fail replacement_stopped
watch_id && live "$wp" "$ws" || fail replacement_original
oldpid=$wp; oldstart=$ws
: > "$stage/pause.before_initial"
kill -KILL "$oldpid" || fail replacement_kill
n=0
until gone "$oldpid" "$oldstart"; do [ "$n" -lt 5 ] || fail replacement_original_terminal; n=$((n+1)); sleep 1; done
"$stage/$service" restart || fail replacement_restart
n=0
until service_pid && [ "$pid" != "$oldpid" ]; do [ "$n" -lt 5 ] || fail replacement_not_running; n=$((n+1)); sleep 1; done
replacement_pid=$pid
pair=$(proc_pair "$replacement_pid") || fail replacement_proc; set -- $pair; replacement_start=$2
live "$replacement_pid" "$replacement_start" || fail replacement_live
if "$stage/guardian.sh" disarm root "$nonce" > "$stage/foreign-disarm.out" 2>&1; then fail replacement_false_disarm; fi
[ -e "$stage/quarantine" ] && [ ! -e "$stage/disarmed" ] &&
    live "$replacement_pid" "$replacement_start" || fail replacement_signaled
"$stage/$service" stop || fail replacement_cleanup_stop
gone "$replacement_pid" "$replacement_start" && service_absent || fail replacement_cleanup_terminal
echo foreign_same_command_preserved=passed
[ "$(cat /proc/sys/kernel/random/boot_id)" = "$boot" ] || fail boot_changed
ip link show > /tmp/clock-real-links.after || fail link_after
ip -4 route show > /tmp/clock-real-routes.after || fail route_after
ip rule show > /tmp/clock-real-rules.after || fail rule_after
cat /proc/net/udp > /tmp/clock-real-udp.after || fail udp_after
cmp -s /tmp/clock-real-links.before /tmp/clock-real-links.after || fail link_changed
cmp -s /tmp/clock-real-routes.before /tmp/clock-real-routes.after || fail route_changed
cmp -s /tmp/clock-real-rules.before /tmp/clock-real-rules.after || fail rule_changed
cmp -s /tmp/clock-real-udp.before /tmp/clock-real-udp.after || fail udp_changed
echo network_inventory_unchanged=passed
all_terminal || fail final_terminal_sweep
echo fixture=passed

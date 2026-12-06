#!/bin/sh
# Disposable OpenWrt QEMU fixture for the target-capable no-traffic guardian.
set -eu
set +x
umask 077
[ "$#" -ge 6 ] && [ "$#" -le 7 ] || exit 2
leaf=$1; udp=$2; rtt=$3; guard=$4; template=$5; out=$6; mode=${7:-all}
case "$mode" in all|ssh-setup) :;; *) exit 2;; esac
fail() { echo "clock_target_vm_error=$1" >&2; exit 2; }
num() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
[ -f /tmp/wmesh-disposable-vm-authorized ] &&
    [ "$(cat /tmp/wmesh-disposable-vm-authorized)" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] || fail sentinel
{ cat /proc/device-tree/model /proc/device-tree/compatible 2>/dev/null |
  tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; } || fail qemu
for dev in wmbhsta0 wmbhsta1 wmbh0 wmbh1 eth5; do
    [ ! -e "/sys/class/net/$dev" ] || fail t2_interface
done
case "$(ip -4 -o addr show)" in *10.98.99.*|*10.99.99.*) fail t2_address;; esac
for prior in /tmp/wmesh-matched-clock-abi-* /tmp/wmesh-matched-clock-target-*; do
    [ ! -e "$prior" ] && [ ! -L "$prior" ] || fail prior_namespace
done
[ ! -e "$out" ] && [ ! -L "$out" ] || fail prior_output
mkdir -m 0700 "$out" || fail output_create
ip -o link show > "$out/network-before.links" || fail network
ip -4 route show table all > "$out/network-before.routes" || fail network
ip rule show > "$out/network-before.rules" || fail network
cat /proc/net/udp > "$out/network-before.udp" || fail network
boot=$(cat /proc/sys/kernel/random/boot_id) || fail boot
pair() {
    num "$1" && [ -e "/proc/$1" ] && [ -r "/proc/$1/stat" ] || return 1
    IFS= read -r raw < "/proc/$1/stat" || return 1
    case "$raw" in "$1 "*') '*) :;; *) return 1;; esac
    rest=${raw##*) }; set -- $rest
    [ "$#" -ge 20 ] && num "${20}" || return 1
    printf '%s %s\n' "$1" "${20}"
}
gone() {
    [ ! -e "/proc/$1" ] && return 0
    value=$(pair "$1") || return 1
    read -r status actual <<EOF
$value
EOF
    [ "$actual" != "$2" ] || [ "$status" = Z ] || [ "$status" = X ]
}
service_json() { ubus -S call service list "{\"name\":\"$service\"}"; }
service_absent() { [ "$(service_json)" = '{}' ]; }
wait_for() {
    label=$1; shift; n=0
    until "$@"; do n=$((n+1)); [ "$n" -le 12 ] || fail "$label"; sleep 1; done
}
present() { [ -f "$1" ] && [ ! -L "$1" ]; }
capture_late() {
    name=$1; shift
    if "$@" > "$prefix.$name" 2> "$prefix.$name.err"; then result=0; else result=$?; fi
    printf '%s\n' "$result" > "$prefix.$name.rc" || :
}
late_snapshot() {
    label=$1
    prefix="$out/$nonce-late-$label"
    capture_late utc date -u +%FT%TZ
    capture_late uptime cat /proc/uptime
    capture_late deadline cat "$stage/deadline"
    capture_late stage ls -lna "$stage"
    capture_late service.json service_json
    if [ -f "$stage/transact.owner" ] && [ ! -L "$stage/transact.owner" ]; then
        capture_late owner cat "$stage/transact.owner"
        read -r ob on op os < "$stage/transact.owner" || return
        if [ "$ob" = "$boot" ] && [ "$on" = "$nonce" ] && num "$op" && num "$os"; then
            if [ -e "/proc/$op" ]; then
                capture_late proc.stat cat "/proc/$op/stat"
                capture_late proc.wchan cat "/proc/$op/wchan"
                capture_late proc.syscall cat "/proc/$op/syscall"
                capture_late proc.pair pair "$op"
                if [ "$(cat "$prefix.proc.pair.rc")" = 0 ]; then
                    read -r observed_state observed_start < "$prefix.proc.pair" || :
                    if [ "$observed_start" = "$os" ]; then
                        printf 'exact_live_state=%s\n' "$observed_state" > "$prefix.identity" || :
                    else
                        printf 'identity_changed\n' > "$prefix.identity" || :
                    fi
                fi
            else
                printf 'absent\n' > "$prefix.proc.stat" || :
                printf 'absent\n' > "$prefix.identity" || :
            fi
        else
            printf 'owner_malformed\n' > "$prefix.identity" || :
        fi
    else
        printf 'owner_absent_or_symlink\n' > "$prefix.identity" || :
    fi
}
late_checkpoint() {
    n=0
    until present "$stage/vm.transact.after-disarm.entered"; do
        n=$((n+1)); [ "$n" -le 12 ] || break
        sleep 1
    done
    present "$stage/vm.transact.after-disarm.entered" && return 0
    late_snapshot 12s
    # QEMU took ~15s in the prior raw run. Keep a strict 20s VM-only gate;
    # the actor's 45s deadline and 20s cleanup grace are unchanged.
    n=0
    until present "$stage/vm.transact.after-disarm.entered"; do
        n=$((n+1)); [ "$n" -le 8 ] || break
        sleep 1
    done
    present "$stage/vm.transact.after-disarm.entered" && return 0
    late_snapshot 20s
    # Diagnosis only; a late marker cannot turn the 20s gate into a pass.
    n=0
    until present "$stage/vm.transact.after-disarm.entered"; do
        n=$((n+1)); [ "$n" -le 20 ] || break
        sleep 1
    done
    late_snapshot followup
    fail late_entered_20s
}
watch_id() {
    present "$stage/watch.ready" || return 1
    read -r wb wn wp ws < "$stage/watch.ready" || return 1
    [ "$wb" = "$boot" ] && [ "$wn" = "$nonce" ] && num "$wp" && num "$ws"
}
raw_proc() {
    path=$1; pid=$2
    if [ -e "/proc/$pid" ]; then
        [ -r "/proc/$pid/stat" ] || fail proc_unreadable
        cat "/proc/$pid/stat" > "$path" || fail proc_read
    else
        printf 'absent\n' > "$path" || fail proc_write
    fi
}
archive() {
    label=$1
    service_json > "$out/$nonce-$label.service.json" || fail archive_service
    if [ -e "$stage/watch.ready" ]; then
        watch_id || fail archive_watch
        cp "$stage/watch.ready" "$out/$nonce-$label.watch.ready" || fail archive_watch
        raw_proc "$out/$nonce-$label.watch.proc" "$wp"
    fi
    for path in "$stage"/child.*.owner; do
        [ -e "$path" ] || [ -L "$path" ] || continue
        [ -f "$path" ] && [ ! -L "$path" ] || fail archive_child_owner
        name=${path##*/}
        read -r cb cn cp cs < "$path" || fail archive_child_owner
        [ "$cb" = "$boot" ] && [ "$cn" = "$nonce" ] && num "$cp" && num "$cs" || fail archive_child_owner
        cp "$path" "$out/$nonce-$label.$name" || fail archive_child_owner
        raw_proc "$out/$nonce-$label.$name.proc" "$cp"
    done
}
setup() {
    role=$1; nonce=$(printf '%032d' "$2"); seconds=${3:-45}
    stage=/tmp/wmesh-matched-clock-abi-$nonce
    service=wmesh-clock-abi-$role-$nonce-watch
    [ ! -e "$stage" ] && [ ! -L "$stage" ] || fail stage_collision
    [ "$(service_json)" = '{}' ] || fail service_collision
    mkdir -m 0700 "$stage" || fail stage_create
    printf '%s %s %s\n' "$boot" "$nonce" "$role" > "$stage/.host-owner" || fail host_owner
    cp "$leaf" "$stage/leaf" && cp "$udp" "$stage/udp-clock" &&
        cp "$rtt" "$stage/icmp-rtt" && cp "$guard" "$stage/guardian.sh" || fail stage_copy
    sed -e "s/@NONCE@/$nonce/g" -e "s/@ROLE@/$role/g" "$template" > "$stage/$service" || fail init_render
    chmod 0700 "$stage/leaf" "$stage/udp-clock" "$stage/icmp-rtt" "$stage/guardian.sh" "$stage/$service" || fail mode
    read -r uptime remainder < /proc/uptime || fail uptime
    now=${uptime%%.*}; num "$now" || fail uptime
    printf '%s\n' "$((now+seconds))" > "$stage/deadline" || fail deadline
}
start() {
    "$stage/$service" start || fail procd_start
    wait_for ready_file present "$stage/watch.ready"
    "$stage/guardian.sh" ready "$role" "$nonce" || fail ready
    watch_id || fail watch_identity
    archive active
}
grouped_normal() {
    "$stage/$service" start || fail grouped_start
    "$stage/guardian.sh" transact "$role" "$nonce" > "$out/$nonce-transact.stdout" || fail grouped_transact
    watch_id || fail grouped_watch
    [ "$(cat "$out/$nonce-transact.stdout")" = "transact_disarmed $boot $nonce $role $wp $ws" ] || fail grouped_stdout
    [ "$(cat "$stage/transact.receipt")" = "$boot $nonce $role $wp $ws" ] || fail grouped_receipt
    read -r tb tn tp ts < "$stage/transact.owner" || fail grouped_owner
    [ "$tb" = "$boot" ] && [ "$tn" = "$nonce" ] && num "$tp" && num "$ts" &&
        gone "$tp" "$ts" || fail grouped_owner_exit
    present "$stage/disarmed" && service_absent && gone "$wp" "$ws" || fail grouped_terminal
    archive terminal
    [ "$(cat "$stage/terminal.service.json")" = '{}' ] || fail grouped_terminal_json
    present "$stage/terminal.watch.proc" && present "$stage/terminal.stop-client.proc" || fail grouped_terminal_proc
}
stop_normal() {
    "$stage/guardian.sh" stop "$role" "$nonce" || fail stop
    wait_for stopped_file present "$stage/stopped"
    "$stage/guardian.sh" verify "$role" "$nonce" || fail verify
    "$stage/guardian.sh" disarm "$role" "$nonce" || fail disarm
    present "$stage/disarmed" && service_absent && gone "$wp" "$ws" || fail false_terminal
    archive terminal
    [ "$(cat "$stage/terminal.service.json")" = '{}' ] || fail terminal_json
    present "$stage/terminal.watch.proc" && present "$stage/terminal.stop-client.proc" || fail terminal_proc
}
retire() {
    archive final
    service_absent || fail retained_service
    for owner in "$stage"/child.*.owner; do
        [ -e "$owner" ] || continue
        read -r cb cn cp cs < "$owner" || fail retire_owner
        gone "$cp" "$cs" || fail retained_child
    done
    if [ -e "$stage/watch.ready" ]; then watch_id && gone "$wp" "$ws" || fail retained_watcher; fi
    tar -cf "$out/$nonce-state.tar" -C /tmp "wmesh-matched-clock-abi-$nonce" || fail archive_state
    rm "$stage/$service" || fail init_remove
    rm -r "$stage" || fail stage_remove
}

if [ "$mode" = ssh-setup ]; then
    setup root 6; start; wait_for complete_ssh present "$stage/complete"
    : > "$stage/vm.pause.transact" || fail transact_pause
    archive ssh-ready
    echo clock_target_ssh_stage_ready=passed
    exit 0
fi

# Root and relay both execute only the static clock path, then prove terminal.
setup root 1; grouped_normal; retire
echo clock_target_root_normal=passed
setup relay 2; grouped_normal; retire
echo clock_target_relay_normal=passed

# A lost stdout after exact disarm cannot become a false successful reply or
# trigger a second mutator. The durable terminal state remains auditable.
setup root 10; : > "$stage/vm.pause.transact-after-disarm" || fail late_pause
"$stage/$service" start || fail late_start
"$stage/guardian.sh" transact root "$nonce" > "$out/$nonce-late.stdout" 2> "$out/$nonce-late.stderr" & transaction_pid=$!
late_checkpoint
read -r tb tn tp ts < "$stage/transact.owner" || fail late_owner
[ "$tb" = "$boot" ] && [ "$tn" = "$nonce" ] && [ "$tp" = "$transaction_pid" ] && num "$ts" || fail late_owner
transaction_pair=$(pair "$tp") || fail late_proc
read -r transaction_state transaction_start <<EOF
$transaction_pair
EOF
[ "$transaction_start" = "$ts" ] && [ "$transaction_state" != Z ] && [ "$transaction_state" != X ] || fail late_identity
kill -KILL "$transaction_pid" || fail late_kill
if wait "$transaction_pid"; then fail late_false_success; fi
wait_for late_exit gone "$tp" "$ts"
rm "$stage/vm.pause.transact-after-disarm" || fail late_release
[ ! -s "$out/$nonce-late.stdout" ] && [ ! -e "$stage/transact.receipt" ] &&
    present "$stage/disarmed" && service_absent || fail late_terminal
watch_id || fail late_watch
archive terminal
retire
echo clock_target_late_output_no_false_success=passed

# Stop wins before procd starts: watcher may register but cannot fork a leaf.
setup root 7
"$stage/guardian.sh" stop root "$nonce" || fail stop_before_start
"$stage/$service" start || fail stopped_procd_start
wait_for stopped_watch present "$stage/stopped"
"$stage/guardian.sh" ready root "$nonce" || fail stopped_ready
watch_id || fail stopped_identity
[ ! -e "$stage/launch.root-udp.intent" ] && [ ! -e "$stage/launch.root-rtt.intent" ] || fail stopped_child_launch
"$stage/guardian.sh" disarm root "$nonce" || fail stopped_disarm
archive terminal
retire
echo clock_target_stop_before_start=passed

# STOP keeps a stopped watcher from claiming terminal; after CONT it can be
# externally stopped only under fixture ownership and the quarantine is kept.
setup root 3; start; wait_for complete_stop present "$stage/complete"
kill -STOP "$wp" || fail watcher_sigstop
"$stage/guardian.sh" stop root "$nonce" || fail stop_stopped_watcher
if "$stage/guardian.sh" disarm root "$nonce" > "$out/$nonce-disarm-denied.txt" 2>&1; then fail stopped_watcher_false_disarm; fi
present "$stage/quarantine" && [ ! -e "$stage/disarmed" ] || fail stopped_watcher_false_terminal
kill -CONT "$wp" || fail watcher_cont
"$stage/$service" stop || fail stopped_watcher_fixture_stop
wait_for stopped_service service_absent
archive quarantined
retire
echo clock_target_sigstop_quarantine=passed

# QEMU-only /proc fault: guard must preserve service and quarantine, then the
# fixture cleans exact owned procd after archiving refusal.
setup root 4; start; wait_for complete_proc present "$stage/complete"
: > "$stage/vm.proc.unknown"
if "$stage/guardian.sh" ready root "$nonce" > "$out/$nonce-ready-denied.txt" 2>&1; then fail unknown_proc_false_ready; fi
present "$stage/quarantine" && [ ! -e "$stage/disarmed" ] || fail unknown_proc_false_terminal
rm "$stage/vm.proc.unknown" || fail fault_remove
"$stage/$service" stop || fail unknown_proc_fixture_stop
wait_for unknown_service service_absent
archive quarantined
retire
echo clock_target_unknown_proc_quarantine=passed

# Same-command replacement with a new PID/start must be refused. The VM-only
# pause keeps the replacement alive before it sees the retained initial receipt.
setup root 5; start; wait_for complete_replace present "$stage/complete"
"$stage/guardian.sh" stop root "$nonce" || fail replacement_stop
wait_for replacement_stopped present "$stage/stopped"
"$stage/$service" stop || fail replacement_original_stop
wait_for replacement_absent service_absent
wait_for replacement_original_exit gone "$wp" "$ws"
: > "$stage/vm.pause.before-initial"
"$stage/$service" start || fail foreign_start
foreign_json=$(service_json) || fail foreign_service_read
foreign_pid=$(jsonfilter -s "$foreign_json" -e "@[\"$service\"].instances.instance1.pid") || fail foreign_pid
foreign_cmd=$(jsonfilter -s "$foreign_json" -e "@[\"$service\"].instances.instance1.command[1]") || fail foreign_cmd
[ "$foreign_cmd" = "$stage/guardian.sh" ] && [ "$foreign_pid" != "$wp" ] || fail replacement_not_same_command
foreign_pair=$(pair "$foreign_pid") || fail foreign_proc
read -r foreign_state foreign_start <<EOF
$foreign_pair
EOF
printf '%s\n' "$foreign_json" > "$out/$nonce-replacement-before.service.json"
raw_proc "$out/$nonce-replacement-before.proc" "$foreign_pid"
if "$stage/guardian.sh" disarm root "$nonce" > "$out/$nonce-foreign-disarm.txt" 2>&1; then fail foreign_false_disarm; fi
[ "$(service_json)" = "$foreign_json" ] && ! gone "$foreign_pid" "$foreign_start" || fail foreign_signaled
service_json > "$out/$nonce-replacement-after.service.json" || fail foreign_archive
raw_proc "$out/$nonce-replacement-after.proc" "$foreign_pid"
rm "$stage/vm.pause.before-initial" || fail foreign_pause_release
"$stage/$service" stop || fail foreign_fixture_stop
wait_for foreign_absent service_absent
archive quarantined
retire
echo clock_target_replacement_refused=passed

# Stop client is held before its single-process ubus exec. The guardian must
# kill/drain that exact child, quarantine, and never allow a late name delete.
setup root 8 55; start; wait_for complete_blocked present "$stage/complete"
"$stage/guardian.sh" stop root "$nonce" || fail blocked_stop_request
wait_for blocked_stopped present "$stage/stopped"
watch_id || fail blocked_watch
original_pid=$wp; original_start=$ws
: > "$stage/vm.pause.stop-client"
"$stage/guardian.sh" disarm root "$nonce" > "$out/$nonce-blocked-disarm.txt" 2>&1 & disarm_pid=$!
wait_for blocked_entered present "$stage/vm.stop-client.entered"
read -r eb en ep es < "$stage/vm.stop-client.entered" || fail blocked_entry_read
[ "$eb" = "$boot" ] && [ "$en" = "$nonce" ] && num "$ep" && num "$es" || fail blocked_entry_identity
if wait "$disarm_pid"; then fail blocked_false_disarm; fi
blocked_json=$(service_json) || fail blocked_service_read
blocked_pid=$(jsonfilter -s "$blocked_json" -e "@[\"$service\"].instances.instance1.pid") || fail blocked_pid_read
gone "$ep" "$es" && present "$stage/quarantine" &&
    [ ! -e "$stage/disarmed" ] && [ "$blocked_pid" = "$original_pid" ] || fail blocked_false_terminal
rm "$stage/vm.pause.stop-client" || fail blocked_release
sleep 2
service_json > "$out/$nonce-blocked-late.service.json" || fail blocked_late_service
late_json=$(cat "$out/$nonce-blocked-late.service.json") || fail blocked_late_read
late_pid=$(jsonfilter -s "$late_json" -e "@[\"$service\"].instances.instance1.pid") || fail blocked_late_pid
[ "$late_pid" = "$original_pid" ] &&
    ! gone "$original_pid" "$original_start" || fail blocked_late_delete
"$stage/$service" stop || fail blocked_fixture_stop
wait_for blocked_absent service_absent
archive quarantined
retire
echo clock_target_blocked_stop_no_late_delete=passed

ip -o link show > "$out/network-after.links" || fail network_after
ip -4 route show table all > "$out/network-after.routes" || fail network_after
ip rule show > "$out/network-after.rules" || fail network_after
cat /proc/net/udp > "$out/network-after.udp" || fail network_after
for name in links routes rules udp; do
    cmp "$out/network-before.$name" "$out/network-after.$name" >/dev/null || fail "network_$name"
done
echo clock_target_network_unchanged=passed
echo clock_target_vm_fixture=passed

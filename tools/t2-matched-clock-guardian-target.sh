#!/bin/sh
# Target-capable no-traffic clock guardian. Host live admission remains disabled.
set -eu
set +x
umask 077

action=${1:-}
role=${2:-}
nonce=${3:-}
case "$role" in root|relay) :;; *) exit 2;; esac
[ "${#nonce}" -eq 32 ] || exit 2
case "$nonce" in *[!0-9a-f]*) exit 2;; esac
stage=/tmp/wmesh-matched-clock-abi-$nonce
service=wmesh-clock-abi-$role-$nonce-watch
boot=$(cat /proc/sys/kernel/random/boot_id) || exit 2

stage_valid=0
die() {
    printf 'clock_guard_error=%s\n' "$1" >&2
    if [ "$stage_valid" = 1 ] && [ ! -e "$stage/quarantine" ] &&
       [ ! -L "$stage/quarantine" ]; then
        printf '%s %s %s\n' "$boot" "$nonce" "$1" > "$stage/quarantine" || :
    fi
    exit 2
}
num() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
owned() {
    [ -f "$1" ] && [ ! -L "$1" ] || return 1
    required_mode=$2
    listing=$(ls -ldn "$1") || return 1
    set -- $listing
    case "$required_mode" in 600) [ "$1" = -rw------- ];; 700) [ "$1" = -rwx------ ];; *) return 1;; esac &&
        [ "$2" = 1 ] && [ "$3" = 0 ] && [ "$4" = 0 ]
}
owned_fifo() {
    [ -p "$1" ] && [ ! -L "$1" ] || return 1
    listing=$(ls -ldn "$1") || return 1
    set -- $listing
    [ "$1" = prw------- ] && [ "$2" = 1 ] && [ "$3" = 0 ] && [ "$4" = 0 ]
}
target_gate() {
    [ -r /proc/sys/kernel/random/boot_id ] && [ -r /proc/uptime ] &&
        [ -f /etc/openwrt_release ] || return 1
    case "$(uname -m)" in aarch64|arm64) :;; *) return 1;; esac
    for tool in ubus jsonfilter flock sha256sum; do
        command -v "$tool" >/dev/null 2>&1 || return 1
    done
}
vm_fault_mode() {
    [ -f /tmp/wmesh-disposable-vm-authorized ] &&
        [ "$(cat /tmp/wmesh-disposable-vm-authorized)" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] &&
        { cat /proc/device-tree/model /proc/device-tree/compatible 2>/dev/null |
          tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; }
}
proc_pair() {
    if [ -e "$stage/vm.proc.unknown" ] || [ -L "$stage/vm.proc.unknown" ]; then
        vm_fault_mode || return 1
        return 1
    fi
    num "$1" && [ -e "/proc/$1" ] && [ -r "/proc/$1/stat" ] || return 1
    IFS= read -r raw < "/proc/$1/stat" || return 1
    case "$raw" in "$1 "*') '*) :;; *) return 1;; esac
    rest=${raw##*) }
    set -- $rest
    [ "$#" -ge 20 ] || return 1
    state=$1
    shift 19
    num "$1" && printf '%s %s\n' "$state" "$1"
}
live() {
    expected=$2
    pair=$(proc_pair "$1") || return 1
    set -- $pair
    [ "$2" = "$expected" ] && [ "$1" != Z ] && [ "$1" != X ]
}
gone() {
    expected=$2
    [ ! -e "/proc/$1" ] && return 0
    pair=$(proc_pair "$1") || return 1
    set -- $pair
    [ "$2" != "$expected" ] || [ "$1" = Z ] || [ "$1" = X ]
}
lock_take() {
    [ ! -L "$stage/decision.lock" ] || return 1
    exec 9> "$stage/decision.lock" || return 1
    n=0
    until flock -n 9; do
        n=$((n+1)); [ "$n" -le 3 ] || return 1
        sleep 1 9>&-
    done
}
lock_drop() { exec 9>&-; }
deadline_ok() {
    owned "$stage/deadline" 600 || return 1
    deadline=$(cat "$stage/deadline") || return 1
    num "$deadline" || return 1
    read -r uptime remainder < /proc/uptime || return 1
    now=${uptime%%.*}
    num "$now" && [ "$now" -lt "$deadline" ]
}
margin_ok() {
    deadline_ok && [ $((deadline - now)) -ge 6 ]
}
transact_margin_ok() {
    # Reserve time for stop, exact procd/PID settle and terminal receipts.
    deadline_ok && [ $((deadline - now)) -ge 25 ]
}
stage_ok() {
    target_gate && [ -d "$stage" ] && [ ! -L "$stage" ] || return 1
    listing=$(ls -ldn "$stage") || return 1
    set -- $listing
    [ "$1" = drwx------ ] && [ "$3" = 0 ] && [ "$4" = 0 ] || return 1
    for spec in \
        'leaf:156d1f5b86b344b7295babf0e0bcb386434911b70acf414d2df367df7e89d946' \
        'udp-clock:adfa144d027adeac886eeac2d877bf39a0133db883cb13c3983676dd30505e84' \
        'icmp-rtt:f10863d0e3d9abd24e4124c3fc59328aec795627d0c582f6294a562b624c8f3b'; do
        name=${spec%%:*}; expected=${spec#*:}
        owned "$stage/$name" 700 || return 1
        digest=$(sha256sum "$stage/$name") || return 1
        [ "${digest%% *}" = "$expected" ] || return 1
    done
    owned "$stage/deadline" 600 && owned "$stage/guardian.sh" 700 &&
        owned "$stage/$service" 700 &&
        line_owned "$stage/.host-owner" "$boot $nonce $role" && stage_namespace_ok
}
stage_namespace_ok() {
    for entry in "$stage"/* "$stage"/.[!.]* "$stage"/..?*; do
        [ -e "$entry" ] || [ -L "$entry" ] || continue
        [ ! -L "$entry" ] || return 1
        name=${entry##*/}
        case "$name" in
            .host-owner) line_owned "$entry" "$boot $nonce $role" || return 1;;
            leaf|udp-clock|icmp-rtt|guardian.sh|"$service") owned "$entry" 700 || return 1;;
            gate."$role"-udp|gate."$role"-rtt) owned_fifo "$entry" || return 1;;
            vm.proc.unknown) vm_fault_mode && owned "$entry" 600 || return 1;;
            vm.pause.before-initial|vm.pause.stop-client|vm.stop-client.entered|vm.pause.transact|vm.transact.entered|vm.pause.transact-after-disarm|vm.transact.after-disarm.entered)
                vm_fault_mode && owned "$entry" 600 || return 1;;
            deadline|decision.lock|watch.initial|watch.ready|service.owned|stop.request|complete|stopped|disarmed|transact.owner|transact.receipt|quarantine|\
            service.stop.intent|service.stop.owner|service.stop.done|terminal.service.json|terminal.watch.proc|terminal.stop-client.proc|\
            terminal.child."$role"-udp.proc|terminal.child."$role"-rtt.proc|\
            launch."$role"-udp.intent|launch."$role"-rtt.intent|\
            child."$role"-udp.owner|child."$role"-udp.spawn|child."$role"-udp.exit|child."$role"-udp.stdout|child."$role"-udp.stderr|\
            child."$role"-rtt.owner|child."$role"-rtt.spawn|child."$role"-rtt.exit|child."$role"-rtt.stdout|child."$role"-rtt.stderr)
                owned "$entry" 600 || return 1;;
            *) return 1;;
        esac
    done
}
watch_receipt() {
    owned "$stage/watch.ready" 600 || return 1
    read -r rb rn rp rs < "$stage/watch.ready" || return 1
    [ "$rb" = "$boot" ] && [ "$rn" = "$nonce" ] &&
        num "$rp" && num "$rs"
}
child_receipt() {
    label=$1
    owned "$stage/child.$label.owner" 600 || return 1
    read -r cb cn cp cs < "$stage/child.$label.owner" || return 1
    [ "$cb" = "$boot" ] && [ "$cn" = "$nonce" ] &&
        num "$cp" && num "$cs"
}
service_running() {
    listing=$(ubus -S call service list "{\"name\":\"$service\"}") || return 1
    running=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.running") || return 1
    pid=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.pid") || return 1
    cmd0=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[0]") || return 1
    cmd1=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[1]") || return 1
    cmd2=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[2]") || return 1
    cmd3=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[3]") || return 1
    cmd4=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[4]") || return 1
    watch_receipt && [ "$running" = true ] && [ "$pid" = "$rp" ] &&
        [ "$cmd0" = /bin/sh ] && [ "$cmd1" = "$stage/guardian.sh" ] &&
        [ "$cmd2" = watch ] && [ "$cmd3" = "$role" ] && [ "$cmd4" = "$nonce" ] &&
        live "$rp" "$rs"
}
service_absent() {
    listing=$(ubus -S call service list "{\"name\":\"$service\"}") || return 1
    [ "$listing" = '{}' ]
}
line_owned() {
    owned "$1" 600 || return 1
    IFS= read -r actual < "$1" || return 1
    [ "$actual" = "$2" ] && [ "$(wc -l < "$1")" -eq 1 ] &&
        [ "$(wc -c < "$1")" -eq "$((${#2}+1))" ]
}
write_once() {
    [ ! -e "$1" ] && [ ! -L "$1" ] || return 1
    set -C
    printf '%s\n' "$2" > "$1" || return 1
    set +C
    line_owned "$1" "$2"
}
stop_client_owner() {
    owned "$stage/service.stop.owner" 600 || return 1
    read -r sb sn sp ss < "$stage/service.stop.owner" || return 1
    [ "$sb" = "$boot" ] && [ "$sn" = "$nonce" ] &&
        num "$sp" && num "$ss" &&
        line_owned "$stage/service.stop.owner" "$boot $nonce $sp $ss"
}
drain_stop_client() {
    count=0
    until gone "$sp" "$ss"; do
        count=$((count+1)); [ "$count" -le 5 ] || break
        sleep 1 9>&-
    done
    if ! gone "$sp" "$ss"; then
        pair=$(proc_pair "$sp") || die stop_client_proc_unknown
        set -- $pair
        [ "$2" = "$ss" ] || die stop_client_identity_drift
        kill -TERM "$sp" || die stop_client_term
        sleep 1 9>&-
    fi
    if ! gone "$sp" "$ss"; then
        pair=$(proc_pair "$sp") || die stop_client_proc_unknown
        set -- $pair
        [ "$2" = "$ss" ] || die stop_client_identity_drift
        kill -KILL "$sp" || die stop_client_kill
        sleep 1 9>&-
    fi
    gone "$sp" "$ss" || die stop_client_live
}
stop_owned_service() {
    if [ -e "$stage/service.stop.intent" ] || [ -L "$stage/service.stop.intent" ]; then
        line_owned "$stage/service.stop.intent" "$boot $nonce $rp $rs $service" || die stop_intent_foreign
        stop_client_owner || die stop_client_owner_missing
    else
        service_running || die foreign_service
        write_once "$stage/service.stop.intent" "$boot $nonce $rp $rs $service" || die stop_intent
        (
            exec 9>&-
            IFS= read -r self_stat < /proc/self/stat || exit 2
            self_pid=${self_stat%% *}; self_tail=${self_stat##*) }
            set -- $self_tail
            [ "$#" -ge 20 ] && num "$self_pid" && num "${20}" || exit 2
            write_once "$stage/service.stop.owner" "$boot $nonce $self_pid ${20}" || exit 2
            service_running || exit 2
            if [ -e "$stage/vm.pause.stop-client" ]; then
                vm_fault_mode && owned "$stage/vm.pause.stop-client" 600 || exit 2
                write_once "$stage/vm.stop-client.entered" "$boot $nonce $self_pid ${20}" || exit 2
                while [ -e "$stage/vm.pause.stop-client" ]; do sleep 1; done
            fi
            # A single ubus process is the only stop mutator. rc.common may
            # fork a late ubus descendant after its parent exits.
            exec ubus -S call service delete "{\"name\":\"$service\"}"
        ) & spawned=$!
        if spawned_pair=$(proc_pair "$spawned"); then
            set -- $spawned_pair; spawned_start=$2
        else
            stop_client_owner || die stop_client_spawn_unknown
            spawned_start=$ss
        fi
        count=0
        until stop_client_owner; do
            count=$((count+1)); [ "$count" -le 3 ] || break
            sleep 1 9>&-
        done
        if ! stop_client_owner; then
            sp=$spawned; ss=$spawned_start
            drain_stop_client
            die stop_client_owner_missing
        fi
        [ "$sp" = "$spawned" ] || die stop_client_pid_mismatch
    fi
    drain_stop_client
    count=0
    until gone "$rp" "$rs" && service_absent; do
        count=$((count+1)); [ "$count" -le 5 ] || die service_not_settled
        sleep 1 9>&-
    done
    [ -e "$stage/service.stop.done" ] ||
        write_once "$stage/service.stop.done" "$boot $nonce $rp $rs $service $sp $ss" || die stop_done
    line_owned "$stage/service.stop.done" "$boot $nonce $rp $rs $service $sp $ss" || die stop_done_foreign
}
terminal_proc() {
    label=$1; target_pid=$2; target_start=$3
    gone "$target_pid" "$target_start" || die terminal_proc_live
    if [ -e "/proc/$target_pid" ]; then
        [ -r "/proc/$target_pid/stat" ] || die terminal_proc_unreadable
        IFS= read -r terminal_raw < "/proc/$target_pid/stat" || die terminal_proc_unreadable
    else
        terminal_raw=absent
    fi
    write_once "$stage/terminal.$label.proc" "$terminal_raw" || die terminal_proc_receipt
    gone "$target_pid" "$target_start" || die terminal_proc_changed
}
launch_clock() {
    label=$1
    lock_take || return 1
    [ ! -e "$stage/stop.request" ] && [ "$(cat /proc/sys/kernel/random/boot_id)" = "$boot" ] &&
        margin_ok && watch_receipt && [ "$rp" = "$$" ] && live "$$" "$rs" || return 1
    [ ! -e "$stage/launch.$label.intent" ] && [ ! -e "$stage/child.$label.owner" ] || return 1
    write_once "$stage/launch.$label.intent" "$boot $nonce $label" || return 1
    mkfifo "$stage/gate.$label" || return 1
    exec 3<> "$stage/gate.$label" || return 1
    "$stage/leaf" "$stage" "$boot" "$nonce" "$label" "$$" "$rs" 3<&3 9<&- &
    child=$!
    write_once "$stage/child.$label.spawn" "$boot $nonce $child" || return 1
    lock_drop
    count=0
    until child_receipt "$label" && [ "$cp" = "$child" ] && live "$cp" "$cs"; do
        [ "$count" -lt 2 ] && deadline_ok && [ ! -e "$stage/stop.request" ] || return 1
        count=$((count+1)); sleep 1
    done
    lock_take || return 1
    [ ! -e "$stage/stop.request" ] && margin_ok &&
        [ "$(cat /proc/sys/kernel/random/boot_id)" = "$boot" ] &&
        watch_receipt && [ "$rp" = "$$" ] && live "$$" "$rs" &&
        child_receipt "$label" && [ "$cp" = "$child" ] && live "$cp" "$cs" || return 1
    printf G >&3 || return 1
    exec 3>&-
    lock_drop
    set +e; wait "$child"; child_rc=$?; set -e
    write_once "$stage/child.$label.exit" "$child_rc" || return 1
    [ "$child_rc" -eq 0 ] && gone "$child" "$cs" || return 1
    owned "$stage/child.$label.stdout" 600 && owned "$stage/child.$label.stderr" 600 &&
        [ ! -s "$stage/child.$label.stderr" ] &&
        [ "$(wc -l < "$stage/child.$label.stdout")" -eq 1 ] &&
        [ "$(wc -c < "$stage/child.$label.stdout")" -le 21 ] || return 1
    clock_value=$(cat "$stage/child.$label.stdout") || return 1
    num "$clock_value" && [ "$clock_value" -gt 0 ]
}

stage_ok || die stage
stage_valid=1
case "$action" in
watch)
    if [ -e "$stage/vm.pause.before-initial" ]; then
        vm_fault_mode && owned "$stage/vm.pause.before-initial" 600 || die vm_pause_foreign
        while [ -e "$stage/vm.pause.before-initial" ]; do sleep 1; done
    fi
    [ ! -e "$stage/watch.initial" ] && [ ! -e "$stage/watch.ready" ] || die respawn
    pair=$(proc_pair "$$") || die self_proc
    set -- $pair; [ "$1" != Z ] && [ "$1" != X ] || die self_proc
    self_start=$2
    write_once "$stage/watch.initial" "$boot $nonce $$ $self_start" || die initial
    write_once "$stage/watch.ready" "$boot $nonce $$ $self_start" || die ready
    [ "$role" = root ] && labels='root-udp root-rtt' || labels='relay-udp relay-rtt'
    for label in $labels; do
        if [ -e "$stage/stop.request" ]; then break; fi
        launch_clock "$label" || die "launch_$label"
    done
    if [ ! -e "$stage/stop.request" ]; then
        write_once "$stage/complete" "$boot $nonce" || die complete
    fi
    while [ ! -e "$stage/stop.request" ]; do deadline_ok || die deadline; sleep 1; done
    write_once "$stage/stopped" "$boot $nonce" || die stopped
    # No child can be released after stop.request. Keep the exact watcher
    # available for a bounded cleanup-only grace, including slow wired SSH.
    owned "$stage/deadline" 600 || die deadline_receipt
    deadline=$(cat "$stage/deadline") || die deadline_receipt
    num "$deadline" || die deadline_receipt
    grace_end=$((deadline+20))
    while :; do
        read -r uptime remainder < /proc/uptime || die uptime_read
        now=${uptime%%.*}; num "$now" || die uptime_read
        [ "$now" -lt "$grace_end" ] || break
        sleep 1
    done
    die disarm_deadline
    ;;
transact)
    # One host SSH call spans the short active window. All authoritative
    # transitions are still the individual, lock-protected local actions.
    # A lost SSH reply leaves an exact process receipt for a wired observer.
    pair=$(proc_pair "$$") || die transact_self_proc
    set -- $pair; [ "$1" != Z ] && [ "$1" != X ] || die transact_self_proc
    write_once "$stage/transact.owner" "$boot $nonce $$ $2" || die transact_owner
    if [ -e "$stage/vm.pause.transact" ] || [ -L "$stage/vm.pause.transact" ]; then
        vm_fault_mode && owned "$stage/vm.pause.transact" 600 || die vm_pause_foreign
        write_once "$stage/vm.transact.entered" "$boot $nonce $$" || die vm_entered
        while [ -e "$stage/vm.pause.transact" ]; do sleep 1; done
    fi
    while :; do
        [ ! -e "$stage/quarantine" ] && [ ! -L "$stage/quarantine" ] || die quarantined
        transact_margin_ok || die transact_margin
        if service_running; then break; fi
        sleep 1
    done
    "$stage/guardian.sh" ready "$role" "$nonce" || die transact_ready
    while :; do
        [ ! -e "$stage/quarantine" ] && [ ! -L "$stage/quarantine" ] || die quarantined
        transact_margin_ok || die transact_margin
        service_running || die transact_service_lost
        if [ -e "$stage/complete" ] || [ -L "$stage/complete" ]; then
            line_owned "$stage/complete" "$boot $nonce" || die complete_foreign
            break
        fi
        sleep 1
    done
    "$stage/guardian.sh" stop "$role" "$nonce" || die transact_stop
    count=0
    until [ -e "$stage/stopped" ] || [ -L "$stage/stopped" ]; do
        [ ! -e "$stage/quarantine" ] && [ ! -L "$stage/quarantine" ] || die quarantined
        service_running || die transact_service_lost
        count=$((count+1)); [ "$count" -le 5 ] || die transact_stop_timeout
        sleep 1
    done
    line_owned "$stage/stopped" "$boot $nonce" || die stopped_foreign
    "$stage/guardian.sh" verify "$role" "$nonce" || die transact_verify
    # The direct ubus stop client may write JSON; keep the host result to one
    # canonical line. Terminal service/proc receipts remain in the stage.
    "$stage/guardian.sh" disarm "$role" "$nonce" >/dev/null || die transact_disarm
    watch_receipt || die transact_watch_receipt
    line_owned "$stage/disarmed" "$boot $nonce $rp $rs" || die transact_terminal
    if [ -e "$stage/vm.pause.transact-after-disarm" ] || [ -L "$stage/vm.pause.transact-after-disarm" ]; then
        vm_fault_mode && owned "$stage/vm.pause.transact-after-disarm" 600 || die vm_pause_foreign
        write_once "$stage/vm.transact.after-disarm.entered" "$boot $nonce $$" || die vm_entered
        while [ -e "$stage/vm.pause.transact-after-disarm" ]; do sleep 1; done
    fi
    line="$boot $nonce $role $rp $rs"
    write_once "$stage/transact.receipt" "$line" || die transact_receipt
    printf 'transact_disarmed %s\n' "$line"
    ;;
ready)
    service_running && deadline_ok || die not_ready
    if [ ! -e "$stage/service.owned" ] && [ ! -L "$stage/service.owned" ]; then
        write_once "$stage/service.owned" "$boot $nonce $rp $rs $service" || die service_receipt
    fi
    owned "$stage/service.owned" 600 || die service_receipt
    read -r ob on op os svc < "$stage/service.owned" || die service_receipt
    [ "$ob" = "$boot" ] && [ "$on" = "$nonce" ] && [ "$op" = "$rp" ] &&
        [ "$os" = "$rs" ] && [ "$svc" = "$service" ] || die service_receipt
    service_running || die service_changed
    ;;
stop)
    lock_take || die lock
    if [ -e "$stage/stop.request" ] || [ -L "$stage/stop.request" ]; then
        line_owned "$stage/stop.request" "$boot $nonce" || die stop_foreign
    else
        write_once "$stage/stop.request" "$boot $nonce" || die stop_write
    fi
    lock_drop
    ;;
verify)
    watch_receipt && line_owned "$stage/complete" "$boot $nonce" &&
        line_owned "$stage/stopped" "$boot $nonce" &&
        line_owned "$stage/stop.request" "$boot $nonce" &&
        [ ! -e "$stage/quarantine" ] && [ ! -L "$stage/quarantine" ] &&
        service_running || die incomplete
    [ "$role" = root ] && labels='root-udp root-rtt' || labels='relay-udp relay-rtt'
    for label in $labels; do
        child_receipt "$label" && owned "$stage/child.$label.exit" 600 &&
            [ "$(cat "$stage/child.$label.exit")" = 0 ] && gone "$cp" "$cs" || die child
    done
    ;;
disarm)
    lock_take || die disarm_lock
    line_owned "$stage/stopped" "$boot $nonce" && watch_receipt &&
        line_owned "$stage/stop.request" "$boot $nonce" || die watcher_identity
    owned "$stage/service.owned" 600 || die service_receipt
    read -r ob on op os svc < "$stage/service.owned" || die service_receipt
    [ "$ob" = "$boot" ] && [ "$on" = "$nonce" ] && [ "$op" = "$rp" ] &&
        [ "$os" = "$rs" ] && [ "$svc" = "$service" ] || die service_receipt
    stop_owned_service
    [ "$role" = root ] && labels='root-udp root-rtt' || labels='relay-udp relay-rtt'
    terminal_proc watch "$rp" "$rs"
    terminal_proc stop-client "$sp" "$ss"
    for label in $labels; do
        if [ -e "$stage/launch.$label.intent" ] || [ -L "$stage/launch.$label.intent" ]; then
            owned "$stage/launch.$label.intent" 600 || die launch_intent_foreign
            child_receipt "$label" || die child_owner_missing
            terminal_proc "child.$label" "$cp" "$cs"
        else
            [ ! -e "$stage/child.$label.owner" ] && [ ! -L "$stage/child.$label.owner" ] || die child_owner_foreign
        fi
    done
    [ ! -e "$stage/quarantine" ] && [ ! -L "$stage/quarantine" ] || die quarantine
    service_absent || die service_reappeared
    write_once "$stage/terminal.service.json" "$listing" || die terminal_service_receipt
    service_absent || die service_reappeared
    write_once "$stage/disarmed" "$boot $nonce $rp $rs" || die disarmed_write
    lock_drop
    ;;
*) die action;;
esac

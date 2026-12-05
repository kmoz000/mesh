#!/bin/sh
# Disposable OpenWrt VM only. Never install or run on T2.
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
service=wmesh-clock-abi-vm-$nonce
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
vm_gate() {
    sentinel=/tmp/wmesh-disposable-vm-authorized
    owned "$sentinel" 600 &&
        [ "$(cat "$sentinel")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] &&
        grep -qi openwrt /etc/os-release &&
        { cat /proc/device-tree/model /proc/device-tree/compatible 2>/dev/null |
          tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; } &&
        ls /sys/bus/virtio/devices/virtio* >/dev/null 2>&1 || return 1
    for iface in wmbhsta0 wmbhsta1 wmbh0 wmbh1 eth5; do
        [ ! -e "/sys/class/net/$iface" ] || return 1
    done
}
proc_pair() {
    num "$1" && [ -r "/proc/$1/stat" ] || return 1
    raw=$(cat "/proc/$1/stat") || return 1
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
        sleep 1
    done
}
lock_drop() { exec 9>&-; }
deadline_ok() {
    owned "$stage/deadline" 600 || return 1
    deadline=$(cat "$stage/deadline") || return 1
    num "$deadline" || return 1
    now=$(awk '{split($1,a,".");print a[1]}' /proc/uptime) || return 1
    num "$now" && [ "$now" -lt "$deadline" ]
}
margin_ok() {
    deadline_ok && [ $((deadline - now)) -ge 6 ]
}
stage_ok() {
    vm_gate && [ -d "$stage" ] && [ ! -L "$stage" ] || return 1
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
    owned "$stage/deadline" 600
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
pause_gate() {
    name=$1
    count=0
    while [ -e "$stage/$name" ]; do
        [ -e "$stage/stop.request" ] && return 0
        [ -f "$stage/$name" ] && [ ! -L "$stage/$name" ] || return 1
        [ "$count" -lt 5 ] && deadline_ok || return 1
        count=$((count+1)); sleep 1
    done
}
pause_initial() {
    count=0
    while [ -e "$stage/pause.before_initial" ]; do
        owned "$stage/pause.before_initial" 600 &&
            [ "$count" -lt 5 ] && deadline_ok || return 1
        count=$((count+1)); sleep 1
    done
}
launch_clock() {
    label=$1
    lock_take || return 1
    [ ! -e "$stage/stop.request" ] && [ "$(cat /proc/sys/kernel/random/boot_id)" = "$boot" ] &&
        margin_ok && watch_receipt && [ "$rp" = "$$" ] && live "$$" "$rs" || return 1
    [ ! -e "$stage/launch.$label.intent" ] && [ ! -e "$stage/child.$label.owner" ] || return 1
    : > "$stage/launch.$label.intent" || return 1
    mkfifo "$stage/gate.$label" || return 1
    exec 3<> "$stage/gate.$label" || return 1
    "$stage/leaf" "$stage" "$boot" "$nonce" "$label" "$$" "$rs" 3<&3 9<&- &
    child=$!
    printf '%s\n' "$child" > "$stage/child.$label.spawn" || return 1
    lock_drop
    count=0
    until child_receipt "$label" && [ "$cp" = "$child" ] && live "$cp" "$cs"; do
        [ "$count" -lt 2 ] && deadline_ok && [ ! -e "$stage/stop.request" ] || return 1
        count=$((count+1)); sleep 1
    done
    pause_gate "pause.owner.$label" || return 1
    lock_take || return 1
    [ ! -e "$stage/stop.request" ] && margin_ok &&
        [ "$(cat /proc/sys/kernel/random/boot_id)" = "$boot" ] &&
        watch_receipt && [ "$rp" = "$$" ] && live "$$" "$rs" &&
        child_receipt "$label" && [ "$cp" = "$child" ] && live "$cp" "$cs" || return 1
    printf G >&3 || return 1
    exec 3>&-
    lock_drop
    set +e; wait "$child"; child_rc=$?; set -e
    printf '%s\n' "$child_rc" > "$stage/child.$label.exit" || return 1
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
    pause_initial || die initial_pause
    [ ! -e "$stage/watch.initial" ] && [ ! -e "$stage/watch.ready" ] || die respawn
    pair=$(proc_pair "$$") || die self_proc
    set -- $pair; [ "$1" != Z ] && [ "$1" != X ] || die self_proc
    self_start=$2
    printf '%s %s %s %s\n' "$boot" "$nonce" "$$" "$self_start" > "$stage/watch.initial" || die initial
    printf '%s %s %s %s\n' "$boot" "$nonce" "$$" "$self_start" > "$stage/watch.ready" || die ready
    [ "$role" = root ] && labels='root-udp root-rtt' || labels='relay-udp relay-rtt'
    for label in $labels; do
        pause_gate "pause.$label" || die "pause_$label"
        if [ -e "$stage/stop.request" ]; then break; fi
        launch_clock "$label" || die "launch_$label"
    done
    if [ ! -e "$stage/stop.request" ]; then
        printf '%s %s\n' "$boot" "$nonce" > "$stage/complete" || die complete
    fi
    while [ ! -e "$stage/stop.request" ]; do deadline_ok || die deadline; sleep 1; done
    printf '%s %s\n' "$boot" "$nonce" > "$stage/stopped" || die stopped
    while deadline_ok; do sleep 1; done
    die disarm_deadline
    ;;
ready)
    service_running && deadline_ok || die not_ready
    if [ ! -e "$stage/service.owned" ] && [ ! -L "$stage/service.owned" ]; then
        printf '%s %s %s %s %s\n' "$boot" "$nonce" "$rp" "$rs" "$service" > "$stage/service.owned" || die service_receipt
    fi
    owned "$stage/service.owned" 600 || die service_receipt
    read -r ob on op os svc < "$stage/service.owned" || die service_receipt
    [ "$ob" = "$boot" ] && [ "$on" = "$nonce" ] && [ "$op" = "$rp" ] &&
        [ "$os" = "$rs" ] && [ "$svc" = "$service" ] || die service_receipt
    service_running || die service_changed
    ;;
stop)
    lock_take || die lock
    [ ! -e "$stage/stop.request" ] && [ ! -L "$stage/stop.request" ] || die duplicate_stop
    : > "$stage/stop.request" || die stop_write
    lock_drop
    ;;
verify)
    watch_receipt && owned "$stage/complete" 600 && [ ! -e "$stage/quarantine" ] || die incomplete
    [ "$role" = root ] && labels='root-udp root-rtt' || labels='relay-udp relay-rtt'
    for label in $labels; do
        child_receipt "$label" && owned "$stage/child.$label.exit" 600 &&
            [ "$(cat "$stage/child.$label.exit")" = 0 ] && gone "$cp" "$cs" || die child
    done
    ;;
disarm)
    owned "$stage/stopped" 600 && watch_receipt && live "$rp" "$rs" || die watcher_identity
    owned "$stage/service.owned" 600 || die service_receipt
    read -r ob on op os svc < "$stage/service.owned" || die service_receipt
    [ "$ob" = "$boot" ] && [ "$on" = "$nonce" ] && [ "$op" = "$rp" ] &&
        [ "$os" = "$rs" ] && [ "$svc" = "$service" ] || die service_receipt
    service_running || die foreign_service
    "$stage/$service" stop || die procd_stop
    count=0
    until gone "$rp" "$rs" && service_absent; do
        [ "$count" -lt 5 ] || die service
        count=$((count+1)); sleep 1
    done
    [ ! -e "$stage/quarantine" ] || die quarantine
    [ ! -e "$stage/disarmed" ] && [ ! -L "$stage/disarmed" ] || die disarmed_collision
    : > "$stage/disarmed" || die disarmed_write
    ;;
*) die action;;
esac

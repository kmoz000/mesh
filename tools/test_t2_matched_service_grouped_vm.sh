#!/bin/sh
# Disposable QEMU/OpenWrt only. Mock children never send network traffic.
set -eu
umask 077
guard_src=$1
init_src=$2
out=$3
sentinel=/tmp/wmesh-disposable-vm-authorized
boot=$(cat /proc/sys/kernel/random/boot_id) || exit 2
idx=$(cat /sys/class/net/br-lan/ifindex) || exit 2
pause_before=/tmp/wmesh-matched-service-v1-vm-pause-before-approval
pause_after=/tmp/wmesh-matched-service-v1-vm-pause-after-approval
pause_disarm=/tmp/wmesh-matched-service-v1-vm-pause-before-disarm
pause_receipt=/tmp/wmesh-matched-service-v1-vm-pause-before-receipt
pause_udp=/tmp/wmesh-matched-service-v1-vm-pause-udp-before-owner
pause_third=/tmp/wmesh-matched-service-v1-vm-pause-before-third-rtt-poll
slow_clock=/tmp/wmesh-matched-service-v1-vm-slow-clock
pause_relay=/tmp/wmesh-matched-service-v1-vm-pause-relay-between
trial=; stage=; state=; service=; txn_pid=; txn_start=
alias6=0; alias5=0; veth6=0; veth5=0; timeline_pid=; delay_file=
fail() { echo "grouped_vm_error=$1" >&2; exit 1; }
num() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
pair() {
    num "$1" && [ -d "/proc/$1" ] || return 1
    line=$(cat "/proc/$1/stat") || return 1
    case "$line" in "$1 "*') '*) :;; *) return 1;; esac
    tail=${line##*) }; [ "$tail" != "$line" ] || return 1
    set -- $tail; [ "$#" -ge 20 ] || return 1
    code=$1; shift 19; num "$1" || return 1
    printf '%s %s\n' "$code" "$1"
}
gone() {
    num "$1" && num "$2" || return 1
    [ -d "/proc/$1" ] || return 0
    result=$(pair "$1") || return 1
    read -r code actual <<EOF
$result
EOF
    [ "$actual" != "$2" ] || [ "$code" = Z ] || [ "$code" = X ]
}
live() {
    result=$(pair "$1") || return 1
    read -r code actual <<EOF
$result
EOF
    [ "$actual" = "$2" ] && { [ "$code" = R ] || [ "$code" = S ]; } &&
        kill -0 "$1" 2>/dev/null
}
owner() {
    [ -f "$state/transact.owner" ] && [ ! -L "$state/transact.owner" ] &&
        [ "$(stat -c '%u:%a:%h' "$state/transact.owner")" = 0:600:1 ] || return 1
    read -r ob on orole op os < "$state/transact.owner" || return 1
    [ "$ob" = "$boot" ] && [ "$on" = "$trial" ] && [ "$orole" = root ] &&
        [ "$(cat "$state/transact.owner")" = "$ob $on $orole $op $os" ] &&
        num "$op" && num "$os" && live "$op" "$os"
}
wait_for() {
    label=$1; shift; n=0
    until "$@"; do
        n=$((n+1)); [ "$n" -le 20 ] || fail "$label"
        sleep 1
    done
}
snapshot() {
    label=$1; dest=$out/$trial-$label
    mkdir -m 0700 "$dest" || return 1
    for name in transact.owner launch.prepare launch.approved launch.target launch.ready \
        commit.before-approval.entered commit.after-approval.entered \
        watch.initial watch.ready watch.pre-stop watch.post-stop \
        stop.request stopped disarmed quarantine; do
        if [ -e "$state/$name" ] || [ -L "$state/$name" ]; then
            ls -ldn "$state/$name" > "$dest/$name.stat" || return 1
            if [ -f "$state/$name" ] && [ ! -L "$state/$name" ]; then
                cat "$state/$name" > "$dest/$name" || return 1
            fi
        else
            printf 'absent\n' > "$dest/$name.absent" || return 1
        fi
    done
    ubus -S call service list "{\"name\":\"$service\"}" > "$dest/service.json" || return 1
    mkdir -m 0700 "$dest/state-files" || return 1
    # The actor's state namespace has no dot-prefixed production entries.
    # This diagnostic captures visible entries only; unknown hidden entries
    # remain a separate namespace gate, not a terminal success assertion.
    for entry in "$state"/*; do
        [ -e "$entry" ] || [ -L "$entry" ] || continue
        name=${entry##*/}
        ls -ldn "$entry" > "$dest/state-files/$name.stat" || return 1
        if [ -f "$entry" ] && [ ! -L "$entry" ]; then
            size=$(stat -c '%s' "$entry") || return 1
            num "$size" || return 1
            # Always cap bytes read. The producer can grow after stat.
            head -c 65536 "$entry" > "$dest/state-files/$name" || return 1
            copied=$(stat -c '%s' "$dest/state-files/$name") || return 1
            num "$copied" || return 1
            if [ "$size" -gt "$copied" ] || [ "$copied" -eq 65536 ]; then
                printf 'observed_size=%s copied=%s capped=65536\n' \
                    "$size" "$copied" > "$dest/state-files/$name.truncated"
            fi
        fi
    done
    for receipt_name in watch.ready child.0.owner child.rtt.owner \
                        child.6.owner child.5.owner; do
        receipt_path=$state/$receipt_name
        [ -f "$receipt_path" ] && [ ! -L "$receipt_path" ] || continue
        read -r ob on op os < "$receipt_path" || return 1
        [ "$ob" = "$boot" ] && [ "$on" = "$trial" ] &&
            num "$op" && num "$os" || return 1
        if [ -d "/proc/$op" ]; then
            cat "/proc/$op/stat" > "$dest/$receipt_name.proc" || return 1
        else
            printf 'absent\n' > "$dest/$receipt_name.proc" || return 1
        fi
    done
    if [ -n "$txn_pid" ]; then
        if [ -d "/proc/$txn_pid" ]; then
            cat "/proc/$txn_pid/stat" > "$dest/transact.proc" || return 1
        else
            printf 'absent\n' > "$dest/transact.proc" || return 1
        fi
    fi
}
watch_timeline() {
    # Failure-only diagnostic. No acceptance predicate reads these files.
    timeline=$out/$trial-watch-timeline.txt
    service_timeline=$out/$trial-watch-service-timeline.jsonl
    rtt_timeline=$out/$trial-rtt-readiness.jsonl
    read -r wb wn wp ws < "$state/watch.initial" || return 1
    [ "$wb" = "$boot" ] && [ "$wn" = "$trial" ] &&
        num "$wp" && num "$ws" || return 1
    tick=0
    while [ "$tick" -lt 20 ]; do
        now=$(awk '{printf "%.0f\n", $1*1000000000}' /proc/uptime) || return 1
        target=-; [ ! -e "$state/launch.target" ] ||
            target=$(cat "$state/launch.target") || return 1
        initial=absent
        if [ -d "/proc/$wp" ]; then
            initial=$(pair "$wp") || initial=unreadable
        fi
        ready=absent; [ ! -e "$state/watch.ready" ] ||
            ready=$(cat "$state/watch.ready") || return 1
        tx=absent; [ ! -e "$state/child.0.owner" ] ||
            tx=$(cat "$state/child.0.owner") || return 1
        rtt_owner=absent; [ ! -e "$state/child.rtt.owner" ] ||
            rtt_owner=$(cat "$state/child.rtt.owner") || return 1
        rtt_bytes=absent; [ ! -e "$state/flow.rtt.csv" ] ||
            rtt_bytes=$(stat -c '%s' "$state/flow.rtt.csv") || return 1
        rtt_ready=0
        if [ "$target" != - ] && [ -f "$state/flow.rtt.csv" ] &&
           grep -qx "# ready=1 arm=A epochs=600 rate_pps=20 payload_bytes=64 ifindex=$idx load_start_mono_ns=$target" "$state/flow.rtt.csv"; then
            rtt_ready=1
        fi
        printf 'tick=%s mono_ns=%s target_ns=%s owner=%s bytes=%s exact_header=%s\n' \
            "$tick" "$now" "$target" "$rtt_owner" "$rtt_bytes" "$rtt_ready" >> "$rtt_timeline" || return 1
        intent=0; [ ! -e "$state/launch.0.intent" ] || intent=1
        stop=0; [ ! -e "$state/stop.request" ] || stop=1
        printf 'tick=%s mono_ns=%s target_ns=%s initial_pid=%s initial_start=%s initial_proc=%s ready=%s tx_owner=%s tx_intent=%s stop=%s\n' \
            "$tick" "$now" "$target" "$wp" "$ws" "$initial" "$ready" "$tx" "$intent" "$stop" >> "$timeline" || return 1
        ubus -S call service list "{\"name\":\"$service\"}" >> "$service_timeline" || return 1
        tick=$((tick+1))
        sleep 1
    done
}
terminal() {
    [ -f "$state/stopped" ] && [ ! -e "$state/quarantine" ] &&
        [ ! -e "$state/active" ] && [ ! -L "$state/active" ]
}
service_absent() {
    [ "$(ubus -S call service list "{\"name\":\"$service\"}")" = '{}' ]
}
fixture_guard() {
    addr_dump=$(ip -4 -o addr show) || return 1
    bridge_path=$(readlink -f /sys/class/net/br-lan) || return 1
    master_path=$(readlink -f /sys/class/net/eth0/master) || return 1
    [ "$(id -u)" = 0 ] && grep -qi openwrt /etc/os-release &&
        [ -f "$sentinel" ] && [ ! -L "$sentinel" ] &&
        [ "$(stat -c '%u:%a' "$sentinel")" = 0:600 ] &&
        [ "$(cat "$sentinel")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] &&
        { cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null |
          tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; } &&
        ls /sys/bus/virtio/devices/virtio* >/dev/null 2>&1 &&
        [ ! -e /sys/class/net/eth5 ] && [ ! -e /sys/class/net/wmbhsta0 ] &&
        [ ! -e /sys/class/net/wmbhsta1 ] &&
        ! printf '%s\n' "$addr_dump" | grep -Eq '10\.(98|99)\.99\.|192\.168\.24\.' &&
        [ "$master_path" = "$bridge_path" ] &&
        [ ! -e "$out" ] && [ ! -L "$out" ] &&
        [ -f "$guard_src" ] && [ -f "$init_src" ]
}
cleanup() {
    rc=$1; set +e
    if [ -n "$timeline_pid" ]; then
        kill -TERM "$timeline_pid" 2>/dev/null || :
        wait "$timeline_pid" 2>/dev/null || :
    fi
    rm -f "$pause_before" "$pause_after" "$pause_disarm" "$pause_receipt" "$pause_udp" \
        "$pause_third" "$pause_relay" "$slow_clock"
    [ -z "$delay_file" ] || rm -f "$delay_file"
    if [ "$rc" -ne 0 ]; then
        [ -z "$trial" ] || snapshot failure
        if [ -n "$timeline_pid" ]; then
            logread -l 200 2>&1 | head -c 65536 > "$out/$trial-procd-stderr-tail.txt" || :
        fi
        echo 'grouped_vm=failed; evidence retained' >&2
    fi
    # A failed case retains aliases and all receipts for diagnosis.
    if [ "$rc" -eq 0 ]; then
        [ "$alias6" -eq 0 ] && [ "$alias5" -eq 0 ] &&
            [ "$veth6" -eq 0 ] && [ "$veth5" -eq 0 ] || rc=1
        [ ! -e /sys/class/net/wmbhsta0 ] &&
            [ ! -e /sys/class/net/wmbhsta1 ] || rc=1
        [ "$(ip -4 -o addr show dev br-lan)" = "$baseline_addr" ] || rc=1
        [ "$(ip -4 route get 192.168.1.2 from 192.168.1.1)" = "$baseline_route" ] || rc=1
        [ "$(readlink /sys/class/net/eth0/master)" = "$baseline_master" ] || rc=1
    fi
    exit "$rc"
}
fixture_guard || fail disposable_guard
mkdir -m 0700 "$out" || fail output
trap 'cleanup $?' EXIT
baseline_addr=$(ip -4 -o addr show dev br-lan) || fail baseline_addr
baseline_route=$(ip -4 route get 192.168.1.2 from 192.168.1.1) || fail baseline_route
baseline_master=$(readlink /sys/class/net/eth0/master) || fail baseline_master
ip addr add 10.98.99.1/30 dev br-lan || fail alias6
alias6=1
ip addr add 10.99.99.1/30 dev br-lan || fail alias5
alias5=1
mock=$out/mock-helper
cat > "$mock" <<'MOCK'
#!/bin/sh
set -eu
case "$1" in
 clock) [ ! -f /tmp/wmesh-matched-service-v1-vm-slow-clock ] || sleep 3
        awk '{printf "%.0f\n", $1*1000000000}' /proc/uptime; exit;;
 probe) delay=/tmp/wmesh-matched-service-v1-vm-delay-rtt-$3
        if [ -f "$delay" ]; then sleep "$(cat "$delay")"; fi
        printf '# ready=1 arm=A epochs=600 rate_pps=20 payload_bytes=64 ifindex=%s load_start_mono_ns=%s\n' "$4" "$5";;
 tx) printf '# ready=1 role=tx arm=A path=0 epochs=%s ifindex=%s\n' "$7" "$4";;
 rx) printf '# ready=1 role=rx arm=%s path=%s epochs=%s ifindex=%s\n' "$2" "$3" "$6" "$5";;
 *) exit 2;;
esac
exec sleep 30
MOCK
chmod 0700 "$mock" || fail mock_mode
if [ "${4:-}" = contain_positive ]; then
    native=${5:-}
    [ -n "$native" ] && [ -f "$native" ] && [ ! -L "$native" ] &&
        [ "$(stat -c '%u:%h' "$native")" = 0:1 ] || fail native_mock_source
    cp "$native" "$mock" || fail native_mock_copy
    chmod 0700 "$mock" || fail native_mock_mode
    [ "$(stat -c '%u:%a:%h' "$mock")" = 0:700:1 ] || fail native_mock_owner
    sha256sum "$native" "$mock" > "$out/native-mock-sha256.txt" ||
        fail native_mock_hash
    nh=$(sha256sum "$native"); nh=${nh%% *}
    mh=$(sha256sum "$mock"); mh=${mh%% *}
    [ "$nh" = "$mh" ] || fail native_mock_changed
fi
mock_sha=$(sha256sum "$mock"); mock_sha=${mock_sha%% *}
new_case() {
    trial=$1
    start_txn=${2:-yes}
    delay_file=/tmp/wmesh-matched-service-v1-vm-delay-rtt-$trial
    stage=/tmp/wmesh-matched-service-v1-root-$trial
    state=/tmp/run/wmesh-matched-service-v1-root-$trial
    service=wmesh-matched-service-v1-root-$trial-watch
    txn_pid=; txn_start=
    [ ! -e "$stage" ] && [ ! -e "$state" ] && service_absent || fail prior_case
    mkdir -m 0700 "$stage" || fail stage
    sed -e "s/^expected_sha=.*/expected_sha=$mock_sha/" \
        -e "s/^expected_rtt_sha=.*/expected_rtt_sha=$mock_sha/" \
        "$guard_src" > "$stage/guard.sh" || fail guard_stage
    sed "s/@TRIAL@/$trial/g" "$init_src" > "$stage/$service" || fail init_stage
    cp "$mock" "$stage/t2-matched-service-udp" || fail udp_stage
    cp "$mock" "$stage/t2-matched-service-icmp-rtt" || fail rtt_stage
    chmod 0755 "$stage/guard.sh" "$stage/$service" \
        "$stage/t2-matched-service-udp" "$stage/t2-matched-service-icmp-rtt" || fail mode
    "$stage/guard.sh" arm root "$trial" "$boot" "$trial" "$idx" "$idx" A 1924187 5197 \
        > "$out/$trial-arm.out" 2> "$out/$trial-arm.err" || fail arm
    if [ "$start_txn" = no ]; then
        wait_for direct_ready test -f "$state/watch.ready"
        snapshot direct-ready || fail direct_ready_snapshot
    else
        "$stage/guard.sh" transact root "$trial" > "$out/$trial-transact.out" \
            2> "$out/$trial-transact.err" & txn_pid=$!
        wait_for owner owner
        read -r ob on orole op os < "$state/transact.owner" || fail owner_read
        [ "$op" = "$txn_pid" ] || fail owner_pid
        txn_start=$os
        snapshot owner || fail owner_snapshot
    fi
}
expect_no_launch() {
    [ ! -e "$state/launch.target" ] && [ ! -L "$state/launch.target" ] &&
        [ ! -e "$state/launch.0.intent" ] && [ ! -L "$state/launch.0.intent" ] &&
        [ ! -e "$state/launch.rtt.intent" ] && [ ! -L "$state/launch.rtt.intent" ]
}
finish_case() {
    # A dead or aborted transaction must not leave an armed service.
    "$stage/guard.sh" stop root "$trial" > "$out/$trial-stop.out" \
        2> "$out/$trial-stop.err" || fail stop
    "$stage/guard.sh" verify root "$trial" > "$out/$trial-verify.out" \
        2> "$out/$trial-verify.err" || fail verify
    "$stage/guard.sh" disarm root "$trial" > "$out/$trial-disarm.out" \
        2> "$out/$trial-disarm.err" || fail disarm
    terminal && service_absent || fail terminal
    if [ -n "$txn_pid" ]; then gone "$txn_pid" "$txn_start" || fail terminal; fi
    snapshot terminal || fail terminal_snapshot
    # Synthetic VM-only storage receipt. This does not qualify real archive/prune.
    printf '%s\n' "$boot $trial vm_mock_only" > "$state/storage.prune.done" || fail vm_prune
    chmod 0600 "$state/storage.prune.done" || fail vm_prune_mode
}
prepared() {
    "$stage/guard.sh" prepare root "$trial" > "$out/$trial-prepare.out" \
        2> "$out/$trial-prepare.err"
}
commit() {
    "$stage/guard.sh" commit root "$trial" > "$out/$trial-commit.out" \
        2> "$out/$trial-commit.err"
}
kill_txn() {
    owner && [ "$op" = "$txn_pid" ] && [ "$os" = "$txn_start" ] || fail txn_changed
    kill -KILL "$txn_pid" || fail txn_kill
    wait "$txn_pid" 2>/dev/null || :
    wait_for txn_exit gone "$txn_pid" "$txn_start"
}

if [ "${4:-}" = late_udp_fork ]; then
    [ ! -e "$pause_udp" ] && [ ! -L "$pause_udp" ] || fail udp_pause_prior
    : > "$pause_udp" || fail udp_pause_create
    new_case 69696969696969696969696969696969
    prepared || fail udp_prepare
    commit & commit_pid=$!
    wait_for udp_fork_pause test -f "$state/pause.0.entered"
    file=$state/vm.pause.0.identity
    [ -f "$file" ] && [ ! -L "$file" ] &&
        [ "$(stat -c '%u:%a:%h' "$file")" = 0:600:1 ] ||
        fail udp_vm_identity
    read -r fb fn fp fs < "$file" || fail udp_vm_identity
    [ "$fb" = "$boot" ] && [ "$fn" = "$trial" ] &&
        num "$fp" && num "$fs" && live "$fp" "$fs" &&
        [ "$(cat "$file")" = "$fb $fn $fp $fs" ] || fail udp_fork_live
    child_pid=$fp; child_start=$fs
    read -r wb wn wp ws < "$state/watch.initial" || fail udp_watch_initial
    [ "$wb" = "$boot" ] && [ "$wn" = "$trial" ] &&
        num "$wp" && num "$ws" && live "$wp" "$ws" &&
        [ "$(cat "$state/watch.ready")" = "$wb $wn $wp $ws" ] ||
        fail udp_watch_changed
    read -r rb rn rp rs < "$state/child.rtt.owner" || fail udp_rtt_owner
    [ "$rb" = "$boot" ] && [ "$rn" = "$trial" ] &&
        num "$rp" && num "$rs" && live "$rp" "$rs" || fail udp_rtt_live
    [ -f "$state/launch.0.intent" ] &&
        [ "$(cat "$state/launch.0.intent")" = "$boot $trial 0" ] &&
        [ ! -e "$state/child.0.owner" ] &&
        [ ! -L "$state/child.0.owner" ] &&
        [ ! -e "$state/child.0.approved" ] &&
        [ ! -L "$state/child.0.approved" ] &&
        [ ! -s "$state/flow.0.csv" ] || fail udp_pre_owner
    "$stage/guard.sh" stop root "$trial" > "$out/$trial-stop.out" \
        2> "$out/$trial-stop.err" & stop_pid=$!
    wait_for udp_stop_request test -f "$state/stop.request"
    if wait "$commit_pid"; then fail udp_commit_passed; fi
    [ -f "$state/quarantine" ] && [ ! -L "$state/quarantine" ] &&
        [ ! -e "$state/stopped" ] && [ ! -L "$state/stopped" ] &&
        [ ! -e "$state/child.0.owner" ] &&
        [ ! -L "$state/child.0.owner" ] && live "$child_pid" "$child_start" ||
        fail udp_false_terminal_before_owner
    snapshot late-udp-before-owner || fail udp_before_snapshot
    rm "$pause_udp" || fail udp_release
    wait_for udp_late_owner test -f "$state/child.0.owner"
    read -r cb cn cp cs < "$state/child.0.owner" || fail udp_late_owner_read
    [ "$cb" = "$boot" ] && [ "$cn" = "$trial" ] &&
        [ "$cp" = "$child_pid" ] && [ "$cs" = "$child_start" ] ||
        fail udp_late_owner_changed
    wait_for udp_late_exit gone "$child_pid" "$child_start"
    [ ! -e "$state/child.0.approved" ] &&
        [ ! -L "$state/child.0.approved" ] &&
        [ ! -s "$state/flow.0.csv" ] || fail udp_late_payload
    wait_for udp_terminal test -f "$state/stopped"
    [ ! -e "$state/quarantine" ] && [ ! -L "$state/quarantine" ] &&
        [ -f "$state/exit.0.status" ] &&
        [ ! -L "$state/exit.0.status" ] &&
        [ "$(stat -c '%u:%a:%h' "$state/exit.0.status")" = 0:600:1 ] &&
        [ "$(cat "$state/watch.ready")" = "$wb $wn $wp $ws" ] &&
        gone "$rp" "$rs" || fail udp_terminal_shape
    exit_status=$(cat "$state/exit.0.status") || fail udp_exit_read
    num "$exit_status" && [ "$exit_status" -ne 0 ] || fail udp_exit_status
    if wait "$stop_pid"; then :; else
        grep -qx 'matched_service_error=stop_unverified' "$out/$trial-stop.err" ||
            fail udp_stop_error
    fi
    "$stage/guard.sh" verify root "$trial" > "$out/$trial-verify.out" \
        2> "$out/$trial-verify.err" || fail udp_verify
    snapshot late-udp-stopped || fail udp_stopped_snapshot
    "$stage/guard.sh" disarm root "$trial" > "$out/$trial-disarm.out" \
        2> "$out/$trial-disarm.err" || fail udp_disarm
    [ ! -e "$state/quarantine" ] && [ -f "$state/disarmed" ] &&
        service_absent && gone "$txn_pid" "$txn_start" &&
        gone "$child_pid" "$child_start" && gone "$rp" "$rs" &&
        gone "$wp" "$ws" &&
        [ "$(cat "$state/watch.pre-stop")" = "$wb $wn $wp $ws" ] &&
        [ "$(cat "$state/watch.post-stop")" = "$wb $wn $wp $ws" ] ||
        fail udp_disarm_terminal
    snapshot late-udp-terminal || fail udp_terminal_snapshot
    ip addr del 10.98.99.1/30 dev br-lan || fail del_alias6
    alias6=0
    ip addr del 10.99.99.1/30 dev br-lan || fail del_alias5
    alias5=0
    echo 'late_udp_fork_drained_without_payload=passed'
    exit 0
fi

if [ "${4:-}" = relay_c_gap ]; then
    [ "${init_src##*/}" = t2-matched-service-v1-relay.init ] &&
        [ -f "$init_src" ] && [ ! -L "$init_src" ] || fail relay_init_source
    trial=68686868686868686868686868686868
    stage=/tmp/wmesh-matched-service-v1-relay-$trial
    state=/tmp/run/wmesh-matched-service-v1-relay-$trial
    service=wmesh-matched-service-v1-relay-$trial-watch
    [ ! -e "$stage" ] && [ ! -L "$stage" ] &&
        [ ! -e "$state" ] && [ ! -L "$state" ] && service_absent ||
        fail relay_prior
    : > "$pause_relay" || fail relay_pause
    ip link add wmbhsta0 type veth peer name vmpeer0 || fail relay_veth6
    veth6=1
    ip link add wmbhsta1 type veth peer name vmpeer1 || fail relay_veth5
    veth5=1
    ip addr add 10.98.99.2/30 dev wmbhsta0 || fail relay_addr6
    ip addr add 10.99.99.2/30 dev wmbhsta1 || fail relay_addr5
    ip link set wmbhsta0 up && ip link set wmbhsta1 up || fail relay_link
    [ ! -e /sys/class/net/wmbhsta0/master ] &&
        [ ! -e /sys/class/net/wmbhsta1/master ] || fail relay_bridge
    idx5=$(cat /sys/class/net/wmbhsta1/ifindex) || fail relay_idx5
    idx6=$(cat /sys/class/net/wmbhsta0/ifindex) || fail relay_idx6
    mkdir -m 0700 "$stage" || fail relay_stage
    sed -e "s/^expected_sha=.*/expected_sha=$mock_sha/" \
        -e "s/^expected_rtt_sha=.*/expected_rtt_sha=$mock_sha/" \
        "$guard_src" > "$stage/guard.sh" || fail relay_guard_stage
    sed "s/@TRIAL@/$trial/g" "$init_src" > "$stage/$service" ||
        fail relay_init_stage
    cp "$mock" "$stage/t2-matched-service-udp" || fail relay_udp_stage
    cp "$mock" "$stage/t2-matched-service-icmp-rtt" || fail relay_rtt_stage
    chmod 0755 "$stage/guard.sh" "$stage/$service" \
        "$stage/t2-matched-service-udp" "$stage/t2-matched-service-icmp-rtt" ||
        fail relay_mode
    arm_started_ms=$(awk '{printf "%.0f\n", $1*1000}' /proc/uptime) ||
        fail relay_arm_clock
    num "$arm_started_ms" || fail relay_arm_clock
    "$stage/guard.sh" arm relay "$trial" "$boot" "$trial" \
        "$idx5" "$idx6" C 1924187 5197 \
        > "$out/$trial-arm.out" 2> "$out/$trial-arm.err" & arm_pid=$!
    wait_for relay_between test -f "$state/vm.relay.between.entered"
    pause_observed_ms=$(awk '{printf "%.0f\n", $1*1000}' /proc/uptime) ||
        fail relay_pause_clock
    num "$pause_observed_ms" || fail relay_pause_clock
    arm_pair=$(pair "$arm_pid") || fail relay_arm_identity
    read -r arm_code arm_start <<EOF
$arm_pair
EOF
    [ "$arm_code" = R ] || [ "$arm_code" = S ] || fail relay_arm_state
    live "$arm_pid" "$arm_start" || fail relay_arm_changed
    read -r wb wn wp ws < "$state/watch.initial" || fail relay_watch_initial
    [ "$wb" = "$boot" ] && [ "$wn" = "$trial" ] &&
        num "$wp" && num "$ws" && live "$wp" "$ws" || fail relay_watch_live
    read -r cb cn cp cs < "$state/child.6.owner" || fail relay_child6
    [ "$cb" = "$boot" ] && [ "$cn" = "$trial" ] &&
        num "$cp" && num "$cs" && live "$cp" "$cs" || fail relay_child6_live
    child_pid=$cp; child_start=$cs
    [ ! -e "$state/launch.5.intent" ] && [ ! -L "$state/launch.5.intent" ] &&
        [ ! -e "$state/child.5.owner" ] && [ ! -L "$state/child.5.owner" ] ||
        fail relay_second_started
    live "$arm_pid" "$arm_start" || fail relay_arm_before_stop
    stop_invoked_ms=$(awk '{printf "%.0f\n", $1*1000}' /proc/uptime) ||
        fail relay_stop_clock
    num "$stop_invoked_ms" || fail relay_stop_clock
    "$stage/guard.sh" stop relay "$trial" > "$out/$trial-stop.out" \
        2> "$out/$trial-stop.err" & stop_pid=$!
    wait_for relay_stop_request test -f "$state/stop.request"
    stop_requested_ms=$(awk '{printf "%.0f\n", $1*1000}' /proc/uptime) ||
        fail relay_stop_clock
    arm_at_request=absent
    if [ -d "/proc/$arm_pid" ]; then
        if ! cat "/proc/$arm_pid/stat" > "$out/$trial-arm-at-request.proc"; then
            printf 'unreadable\n' > "$out/$trial-arm-at-request.proc"
            arm_at_request=unreadable
        else
            arm_at_request=$(pair "$arm_pid") || arm_at_request=malformed
        fi
    else
        printf 'absent\n' > "$out/$trial-arm-at-request.proc" ||
            fail relay_arm_proc_archive
    fi
    printf 'arm_started_ms=%s pause_observed_ms=%s stop_invoked_ms=%s stop_requested_ms=%s arm_pid=%s arm_start=%s observed=%s\n' \
        "$arm_started_ms" "$pause_observed_ms" "$stop_invoked_ms" \
        "$stop_requested_ms" "$arm_pid" "$arm_start" "$arm_at_request" \
        > "$out/$trial-arm-stop-order.txt" ||
        fail relay_order_receipt
    num "$stop_requested_ms" &&
        [ "$pause_observed_ms" -ge "$arm_started_ms" ] &&
        [ "$stop_invoked_ms" -ge "$pause_observed_ms" ] &&
        [ "$stop_requested_ms" -ge "$stop_invoked_ms" ] &&
        [ "$((stop_requested_ms-pause_observed_ms))" -lt 5000 ] &&
        [ ! -s "$out/$trial-arm.err" ] &&
        live "$arm_pid" "$arm_start" || fail relay_arm_before_request
    [ ! -e "$state/launch.5.intent" ] && [ ! -L "$state/launch.5.intent" ] ||
        fail relay_stop_lost
    [ ! -e "$state/child.5.owner" ] && [ ! -L "$state/child.5.owner" ] ||
        fail relay_second_owner
    rm "$pause_relay" || fail relay_pause_release
    wait "$stop_pid" || fail relay_stop
    if wait "$arm_pid"; then fail relay_arm_false_success; fi
    grep -qx 'matched_service_error=receivers_not_ready' "$out/$trial-arm.err" ||
        fail relay_arm_error
    gone "$arm_pid" "$arm_start" || fail relay_arm_terminal
    "$stage/guard.sh" verify relay "$trial" > "$out/$trial-verify.out" \
        2> "$out/$trial-verify.err" || fail relay_verify
    snapshot relay-after-stop || fail relay_stop_snapshot
    [ "$(cat "$state/watch.ready")" = "$wb $wn $wp $ws" ] &&
        gone "$child_pid" "$child_start" &&
        [ ! -e "$state/launch.5.intent" ] && [ ! -L "$state/launch.5.intent" ] &&
        [ ! -e "$state/child.5.owner" ] && [ ! -L "$state/child.5.owner" ] &&
        [ -f "$state/exit.6.status" ] && [ ! -L "$state/exit.6.status" ] &&
        [ "$(cat "$state/exit.6.status")" = 143 ] &&
        [ -f "$state/stopped" ] && [ ! -e "$state/quarantine" ] ||
        fail relay_pre_disarm
    "$stage/guard.sh" disarm relay "$trial" > "$out/$trial-disarm.out" \
        2> "$out/$trial-disarm.err" || fail relay_disarm
    [ "$(cat "$state/watch.pre-stop")" = "$wb $wn $wp $ws" ] &&
        [ "$(cat "$state/watch.post-stop")" = "$wb $wn $wp $ws" ] &&
        gone "$wp" "$ws" && service_absent &&
        [ -f "$state/disarmed" ] && [ ! -e "$state/quarantine" ] ||
        fail relay_terminal
    snapshot relay-terminal || fail relay_terminal_snapshot
    ip link del wmbhsta0 || fail relay_del_veth6
    veth6=0
    ip link del wmbhsta1 || fail relay_del_veth5
    veth5=0
    ip addr del 10.98.99.1/30 dev br-lan || fail del_alias6
    alias6=0
    ip addr del 10.99.99.1/30 dev br-lan || fail del_alias5
    alias5=0
    echo 'relay_c_between_band_stop=passed'
    exit 0
fi

if [ "${4:-}" = intent_symlink ]; then
    : > "$pause_third" || fail symlink_pause
    new_case 65656565656565656565656565656565
    printf '4\n' > "$delay_file" || fail symlink_delay
    prepared || fail symlink_prepare
    commit & commit_pid=$!
    wait_for symlink_poll3 test -f "$state/vm.rtt.pause.entered"
    read -r cb cn cp cs < "$state/child.rtt.owner" || fail symlink_child_receipt
    [ "$cb" = "$boot" ] && [ "$cn" = "$trial" ] &&
        num "$cp" && num "$cs" && live "$cp" "$cs" || fail symlink_child_live
    child_pid=$cp; child_start=$cs
    external=/tmp/t2-matched-vm-exit-external-$trial
    [ ! -e "$external" ] && [ ! -L "$external" ] || fail symlink_external_prior
    mkdir -m 0700 "$external" || fail symlink_external_dir
    printf 'EXTERNAL_SENTINEL_UNCHANGED\n' > "$external/keep" || fail symlink_external_keep
    before=$(sha256sum "$external/keep") || fail symlink_external_hash
    [ ! -e "$external/exit.status" ] && [ ! -L "$external/exit.status" ] ||
        fail symlink_external_target_prior
    [ ! -e "$state/exit.rtt.status" ] && [ ! -L "$state/exit.rtt.status" ] ||
        fail symlink_exit_prior
    ln -s "$external/exit.status" "$state/exit.rtt.status" || fail symlink_insert
    [ -L "$state/exit.rtt.status" ] && [ ! -e "$state/exit.rtt.status" ] ||
        fail symlink_not_broken
    if "$stage/guard.sh" stop root "$trial" > "$out/$trial-symlink-stop.out" \
        2> "$out/$trial-symlink-stop.err"; then fail symlink_stop_passed; fi
    rm "$pause_third" "$delay_file" || fail symlink_pause_release
    if wait "$commit_pid"; then fail symlink_commit_passed; fi
    wait "$txn_pid" 2>/dev/null || :
    wait_for symlink_txn_exit gone "$txn_pid" "$txn_start"
    wait_for symlink_child_drained gone "$child_pid" "$child_start"
    [ "$(sha256sum "$external/keep")" = "$before" ] &&
        [ ! -e "$external/exit.status" ] && [ ! -L "$external/exit.status" ] &&
        [ -L "$state/exit.rtt.status" ] &&
        [ ! -e "$state/stopped" ] && [ ! -L "$state/stopped" ] &&
        [ ! -e "$state/disarmed" ] && [ ! -L "$state/disarmed" ] &&
        [ -f "$state/quarantine" ] && [ ! -L "$state/quarantine" ] &&
        [ ! -e "$state/child.0.owner" ] || fail symlink_false_terminal
    printf '%s\n' "$before" > "$out/$trial-external-before.sha256" || fail symlink_archive
    sha256sum "$external/keep" > "$out/$trial-external-after.sha256" || fail symlink_archive
    ls -ldn "$state/exit.rtt.status" "$external" "$external/keep" > "$out/$trial-external-stat.txt" || fail symlink_archive
    snapshot symlink-quarantined || fail symlink_snapshot
    ip addr del 10.98.99.1/30 dev br-lan || fail del_alias6
    alias6=0
    ip addr del 10.99.99.1/30 dev br-lan || fail del_alias5
    alias5=0
    echo 'intent_symlink_drain_quarantine=passed'
    exit 0
fi

if [ "${4:-}" = timing ]; then
    new_case 61616161616161616161616161616161
    printf '1\n' > "$delay_file" || fail timing_delay_file
    prepared || fail timing_prepare
    commit || fail timing_delayed_commit
    rm "$delay_file" || fail timing_delay_clear
    read -r tb tn target < "$state/launch.ready" || fail timing_target_read
    [ "$tb" = "$boot" ] && [ "$tn" = "$trial" ] && num "$target" || fail timing_target_shape
    read -r sampled target_receipt lead < "$state/vm.auto.target" || fail timing_auto_read
    case "$sampled" in sampled_ns=*) sample=${sampled#sampled_ns=};; *) fail timing_auto_shape;; esac
    num "$sample" || fail timing_auto_shape
    [ "$lead" = lead_ns=15000000000 ] &&
        [ "$target_receipt" = "target_ns=$target" ] &&
        [ "$((target-sample))" -eq 15000000000 ] || fail timing_auto_lead
    deadline=$(cat "$state/deadline") || fail timing_deadline_read
    num "$deadline" &&
        [ "$((deadline*1000000000-target-20950000000))" -ge 5000000000 ] ||
        fail timing_terminal_margin
    [ -f "$state/child.0.owner" ] &&
        grep -qx "# ready=1 arm=A epochs=600 rate_pps=20 payload_bytes=64 ifindex=$idx load_start_mono_ns=$target" "$state/flow.rtt.csv" ||
        fail timing_delayed_ready
    snapshot timing-delayed-ready || fail timing_delayed_snapshot
    "$stage/guard.sh" stop root "$trial" > "$out/$trial-timing-stop.out" \
        2> "$out/$trial-timing-stop.err" || fail timing_stop
    wait "$txn_pid" 2>/dev/null || :
    finish_case
    [ -f "$state/child.0.owner" ] && [ -f "$state/exit.0.status" ] &&
        num "$(cat "$state/exit.0.status")" || fail timing_udp_terminal_receipt
    echo 'timing_delayed_header=passed'

    new_case 62626262626262626262626262626262
    prepared || fail timing_slow_prepare
    : > "$slow_clock" || fail timing_slow_marker
    if commit; then fail timing_slow_commit_passed; fi
    rm "$slow_clock" || fail timing_slow_clear
    grep -Eq '^matched_service_error=(grouped_commit_admission|grouped_prepare_expired)$' \
        "$out/$trial-commit.err" || fail timing_slow_wrong_error
    if [ -e "$state/launch.approved" ] || [ -L "$state/launch.approved" ]; then
        [ -f "$state/launch.approved" ] && [ ! -L "$state/launch.approved" ] &&
            [ "$(cat "$state/launch.approved")" = "$boot $trial" ] ||
            fail timing_slow_approval_shape
    fi
    expect_no_launch &&
        [ ! -e "$state/child.rtt.owner" ] && [ ! -L "$state/child.rtt.owner" ] &&
        [ ! -e "$state/child.0.owner" ] && [ ! -L "$state/child.0.owner" ] ||
        fail timing_slow_launched
    snapshot timing-slow-clock || fail timing_slow_snapshot
    finish_case
    echo 'timing_slow_clock_lease=passed'

    new_case 63636363636363636363636363636363
    printf '4\n' > "$delay_file" || fail timing_stop_delay
    : > "$pause_third" || fail timing_pause
    prepared || fail timing_stop_prepare
    commit & commit_pid=$!
    wait_for timing_poll3 test -f "$state/vm.rtt.pause.entered"
    "$stage/guard.sh" stop root "$trial" > "$out/$trial-timing-stop.out" \
        2> "$out/$trial-timing-stop.err" || fail timing_stop_poll3
    rm "$pause_third" "$delay_file" || fail timing_poll3_release
    if wait "$commit_pid"; then fail timing_stopped_commit_passed; fi
    [ ! -e "$state/child.0.owner" ] && [ ! -L "$state/child.0.owner" ] ||
        fail timing_stopped_udp_started
    snapshot timing-stopped-poll3 || fail timing_stopped_snapshot
    wait "$txn_pid" 2>/dev/null || :
    finish_case
    echo 'timing_stop_during_poll3=passed'

    new_case 64646464646464646464646464646464 no
    printf '4\n' > "$delay_file" || fail timing_direct_delay
    now=$("$mock" clock) || fail timing_direct_clock
    num "$now" || fail timing_direct_clock_shape
    target=$((now+15000000000))
    if "$stage/guard.sh" launch root "$trial" "$target" \
        > "$out/$trial-direct-launch.out" 2> "$out/$trial-direct-launch.err"; then
        fail timing_direct_late_passed
    fi
    grep -qx 'matched_service_error=rtt_not_ready' \
        "$out/$trial-direct-launch.err" || fail timing_direct_error
    [ "$(grep -c '^poll=' "$state/vm.rtt.poll")" -eq 3 ] &&
        ! grep -q '^poll=3 ' "$state/vm.rtt.poll" &&
        [ ! -e "$state/child.0.owner" ] || fail timing_direct_extra_poll
    rm "$delay_file" || fail timing_direct_delay_clear
    snapshot timing-direct-refused || fail timing_direct_snapshot
    finish_case
    echo 'timing_direct_two_polls=passed'
    ip addr del 10.98.99.1/30 dev br-lan || fail del_alias6
    alias6=0
    ip addr del 10.99.99.1/30 dev br-lan || fail del_alias5
    alias5=0
    echo 'timing_vm_network_restored=passed'
    exit 0
fi

if [ "${4:-}" = contain_positive ]; then
    [ ! -e "$pause_disarm" ] && [ ! -L "$pause_disarm" ] || fail contain_pause_prior
    : > "$pause_disarm" || fail contain_pause_create
    new_case 70707070707070707070707070707070
    prepared || fail contain_positive_prepare
    commit || fail contain_positive_commit
    # The actor waits through target+21s; the mock children run for 30s.
    # This bound is VM observation only and never extends the actor deadline.
    i=0
    until [ -f "$state/transact.before-disarm.entered" ] &&
          [ ! -L "$state/transact.before-disarm.entered" ]; do
        i=$((i+1)); [ "$i" -le 45 ] || fail contain_positive_stopped
        sleep 1
    done
    "$stage/guard.sh" verify root "$trial" > "$out/$trial-before-contain-verify.out" \
        2> "$out/$trial-before-contain-verify.err" || fail contain_positive_stopped_verify
    target=$(cat "$state/launch.target") || fail contain_positive_target
    num "$target" || fail contain_positive_target
    for band in rtt 0; do
        receipt=$state/child.$band.owner
        [ -f "$receipt" ] && [ ! -L "$receipt" ] &&
            [ "$(stat -c '%u:%a:%h' "$receipt")" = 0:600:1 ] || fail contain_positive_child_receipt
        read -r cb cn cp cs < "$receipt" || fail contain_positive_child_receipt
        [ "$cb" = "$boot" ] && [ "$cn" = "$trial" ] && num "$cp" && num "$cs" &&
            [ "$(cat "$receipt")" = "$cb $cn $cp $cs" ] && gone "$cp" "$cs" ||
            fail contain_positive_child_exit
        [ -f "$state/child.$band.approved" ] && [ ! -L "$state/child.$band.approved" ] &&
            [ "$(cat "$state/child.$band.approved")" = "$cb $cn $cp $cs" ] &&
            [ -f "$state/exit.$band.status" ] && [ ! -L "$state/exit.$band.status" ] &&
            [ "$(stat -c '%u:%a:%h' "$state/exit.$band.status")" = 0:600:1 ] &&
            [ "$(cat "$state/exit.$band.status")" = 0 ] &&
            [ ! -s "$state/flow.$band.err" ] || fail contain_positive_child_status
    done
    grep -Fqx "# ready=1 arm=A epochs=600 rate_pps=20 payload_bytes=64 ifindex=$idx load_start_mono_ns=$target" \
        "$state/flow.rtt.csv" || fail contain_positive_rtt_header
    grep -Fqx "# ready=1 role=tx arm=A path=0 epochs=5197 ifindex=$idx" \
        "$state/flow.0.csv" || fail contain_positive_udp_header
    [ "$(wc -l < "$state/flow.rtt.csv")" -eq 1 ] &&
        [ "$(wc -l < "$state/flow.0.csv")" -eq 1 ] || fail contain_positive_mock_rows
    [ -f "$state/stopped" ] && [ ! -L "$state/stopped" ] &&
        [ ! -e "$state/active" ] && [ ! -L "$state/active" ] &&
        [ ! -e "$state/quarantine" ] && [ ! -L "$state/quarantine" ] &&
        [ ! -e "$state/disarmed" ] && [ ! -L "$state/disarmed" ] ||
        fail contain_positive_pre_freeze
    read -r wb wn wp ws < "$state/watch.initial" || fail contain_positive_watch
    [ "$wb" = "$boot" ] && [ "$wn" = "$trial" ] && num "$wp" && num "$ws" &&
        live "$wp" "$ws" &&
        [ "$(cat "$state/watch.ready")" = "$wb $wn $wp $ws" ] || fail contain_positive_watch
    listing=$(ubus -S call service list "{\"name\":\"$service\"}") || fail contain_positive_service
    printf '%s\n' "$listing" > "$out/$trial-before-contain-service.json" || fail contain_positive_service_archive
    [ "$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.running")" = true ] &&
        [ "$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.pid")" = "$wp" ] &&
        [ "$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[1]")" = "$stage/guard.sh" ] &&
        [ "$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.command[2]")" = watch ] ||
        fail contain_positive_service_owner
    snapshot positive-before-freeze || fail contain_positive_snapshot
    "$stage/guard.sh" contain root "$trial" > "$out/$trial-contain.out" \
        2> "$out/$trial-contain.err" || fail contain_positive_freeze
    grep -Fqx "matched_service=contained $boot $trial root $wp $ws" \
        "$out/$trial-contain.out" || fail contain_positive_freeze_receipt
    [ "$(cat "$state/watch.freeze")" = "$boot $trial root $wp $ws" ] &&
        [ "$(cat "$state/contained")" = "$boot $trial root $wp $ws" ] ||
        fail contain_positive_freeze_files
    "$stage/guard.sh" contain_verify root "$trial" > "$out/$trial-contain-verify.out" \
        2> "$out/$trial-contain-verify.err" || fail contain_positive_contain_verify
    if "$stage/guard.sh" disarm root "$trial" > "$out/$trial-disarm-refused.out" \
        2> "$out/$trial-disarm-refused.err"; then fail contain_positive_false_disarm; fi
    grep -qx 'matched_service_error=contained_no_delete' "$out/$trial-disarm-refused.err" ||
        fail contain_positive_disarm_reason
    rm "$pause_disarm" || fail contain_positive_pause_release
    if wait "$txn_pid"; then fail contain_positive_txn_false_success; fi
    wait_for contain_positive_txn_exit gone "$txn_pid" "$txn_start"
    grep -qx 'matched_service_error=contained_no_delete' "$out/$trial-transact.err" ||
        fail contain_positive_txn_reason
    [ ! -e "$state/disarmed" ] && [ ! -L "$state/disarmed" ] &&
        [ ! -e "$state/quarantine" ] && [ ! -L "$state/quarantine" ] &&
        live "$wp" "$ws" || fail contain_positive_terminal_shape
    "$stage/guard.sh" contain_verify root "$trial" > "$out/$trial-final-verify.out" \
        2> "$out/$trial-final-verify.err" || fail contain_positive_final_verify
    snapshot positive-contained || fail contain_positive_final_snapshot
    ip addr del 10.98.99.1/30 dev br-lan || fail del_alias6
    alias6=0
    ip addr del 10.99.99.1/30 dev br-lan || fail del_alias5
    alias5=0
    echo 'contained_positive_retained_service=passed'
    exit 0
fi

if [ "${4:-}" = contain ]; then
    : > "$pause_disarm"
    new_case 90909090909090909090909090909090
    prepared || fail contain_prepare
    commit || fail contain_commit
    i=0
    until [ -e "$state/transact.before-disarm.entered" ]; do
        i=$((i+1)); [ "$i" -le 45 ] || fail contain_before_disarm_timeout
        sleep 1
    done
    "$stage/guard.sh" verify root "$trial" > "$out/$trial-contain-verify.out" \
        2> "$out/$trial-contain-verify.err" || fail contain_verify_before
    # VM mutation: a missing child receipt must prevent freeze publication.
    mv "$state/child.0.owner" "$state/child.0.owner.vm-held" || fail hold_child_owner
    if "$stage/guard.sh" contain root "$trial" > "$out/$trial-contain-missing.out" \
        2> "$out/$trial-contain-missing.err"; then fail missing_owner_contained; fi
    [ ! -e "$state/watch.freeze" ] && [ ! -e "$state/contained" ] ||
        fail missing_owner_froze
    mv "$state/child.0.owner.vm-held" "$state/child.0.owner" || fail restore_child_owner
    printf '1\n' > "$state/exit.0.status" || fail fault_exit_status
    if "$stage/guard.sh" contain root "$trial" > "$out/$trial-contain-bad-exit.out" \
        2> "$out/$trial-contain-bad-exit.err"; then fail bad_exit_contained; fi
    [ ! -e "$state/watch.freeze" ] && [ ! -e "$state/contained" ] ||
        fail bad_exit_froze
    printf '0\n' > "$state/exit.0.status" || fail restore_exit_status
    : > "$state/launch.5.intent"
    if "$stage/guard.sh" contain root "$trial" > "$out/$trial-contain-extra-intent.out" \
        2> "$out/$trial-contain-extra-intent.err"; then fail extra_intent_contained; fi
    [ ! -e "$state/watch.freeze" ] && [ ! -e "$state/contained" ] ||
        fail extra_intent_froze
    rm "$state/launch.5.intent" || fail clear_extra_intent
    "$stage/guard.sh" contain root "$trial" > "$out/$trial-contain.out" \
        2> "$out/$trial-contain.err" || fail contain_commit
    "$stage/guard.sh" contain_verify root "$trial" > "$out/$trial-contained-check.out" \
        2> "$out/$trial-contained-check.err" || fail contain_live_check
    snapshot contained || fail contain_snapshot
    kill_txn
    rm "$pause_disarm" || fail contain_pause_release
    if "$stage/guard.sh" disarm root "$trial" > "$out/$trial-contain-disarm.out" \
        2> "$out/$trial-contain-disarm.err"; then fail contained_name_stop; fi
    grep -qx 'matched_service_error=contained_no_delete' \
        "$out/$trial-contain-disarm.err" || fail contained_refusal
    read -r wb wn wp ws < "$state/watch.ready" || fail contained_owner
    [ "$wb" = "$boot" ] && [ "$wn" = "$trial" ] &&
        live "$wp" "$ws" || fail contained_owner_live
    frozen_tx_owner=$(cat "$state/child.0.owner") || fail contained_tx_owner
    frozen_rtt_owner=$(cat "$state/child.rtt.owner") || fail contained_rtt_owner
    frozen_tx_output=$(sha256sum "$state/flow.0.csv") || fail contained_tx_output
    frozen_rtt_output=$(sha256sum "$state/flow.rtt.csv") || fail contained_rtt_output
    kill -KILL "$wp" || fail contained_kill
    wait_for contained_old_exit gone "$wp" "$ws"
    wait_for frozen_respawn_receipt test -f "$state/watch.frozen-respawn"
    read -r fb fn fp fs < "$state/watch.frozen-respawn" ||
        fail frozen_respawn_read
    [ "$fb" = "$boot" ] && [ "$fn" = "$trial" ] &&
        num "$fp" && num "$fs" && [ "$fp" != "$wp" ] ||
        fail frozen_respawn_identity
    wait_for frozen_respawn_exit gone "$fp" "$fs"
    [ -e "$state/quarantine" ] && [ ! -L "$state/quarantine" ] ||
        fail frozen_respawn_not_quarantined
    tick=0
    while [ "$tick" -lt 5 ]; do
        listing=$(ubus -S call service list "{\"name\":\"$service\"}") ||
            fail contained_service_read
        printf 'tick=%s listing=%s\n' "$tick" "$listing" >> "$out/$trial-post-freeze-service.jsonl" || fail contained_service_archive
        if [ "$listing" != '{}' ]; then
            running=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.running") ||
                fail contained_service_shape
            case "$running" in
                true)
                    newpid=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.pid") ||
                        fail contained_new_pid_read
                    num "$newpid" && [ "$newpid" != "$wp" ] ||
                        fail contained_new_pid_shape
                    newpair=$(pair "$newpid") || fail contained_new_proc
                    printf 'tick=%s pid=%s proc=%s\n' "$tick" "$newpid" "$newpair" >> "$out/$trial-post-freeze-proc.txt" || fail contained_proc_archive;;
                false) :;;
                *) fail contained_service_shape;;
            esac
        fi
        [ ! -e "$state/watch.gen.000002" ] && [ ! -L "$state/watch.gen.000002" ] &&
            [ "$(cat "$state/child.0.owner")" = "$frozen_tx_owner" ] &&
            [ "$(cat "$state/child.rtt.owner")" = "$frozen_rtt_owner" ] &&
            [ "$(sha256sum "$state/flow.0.csv")" = "$frozen_tx_output" ] &&
            [ "$(sha256sum "$state/flow.rtt.csv")" = "$frozen_rtt_output" ] &&
            [ ! -e "$state/launch.5.intent" ] && [ ! -e "$state/launch.6.intent" ] ||
                fail contained_relaunch
        tick=$((tick+1))
        sleep 1
    done
    if "$stage/guard.sh" contain_verify root "$trial" > "$out/$trial-after-kill.out" \
        2> "$out/$trial-after-kill.err"; then fail contained_stale_pass; fi
    snapshot after-kill || fail contain_after_kill_snapshot
    ip addr del 10.98.99.1/30 dev br-lan || fail del_alias6
    alias6=0
    ip addr del 10.99.99.1/30 dev br-lan || fail del_alias5
    alias5=0
    echo 'contained_no_name_stop=passed'
    exit 0
fi

if [ "${4:-}" = contain_late ]; then
    [ ! -e "$pause_receipt" ] && [ ! -L "$pause_receipt" ] || fail prior_pause
    : > "$pause_receipt"
    new_case abababababababababababababababab
    prepared || fail late_prepare
    if commit; then fail late_commit_passed; fi
    wait_for late_quarantine test -f "$state/quarantine"
    [ -e "$state/stop.request" ] &&
        [ ! -e "$state/child.rtt.approved" ] &&
        [ ! -L "$state/child.rtt.approved" ] &&
        [ ! -e "$state/child.0.owner" ] || fail late_pre_release
    snapshot before-late-release || fail late_before_snapshot
    rm "$pause_receipt" || fail late_release
    wait_for late_child_owner test -f "$state/child.rtt.owner"
    read -r cb cn cp cs < "$state/child.rtt.owner" || fail late_owner_read
    [ "$cb" = "$boot" ] && [ "$cn" = "$trial" ] &&
        num "$cp" && num "$cs" || fail late_owner_shape
    wait_for late_child_exit gone "$cp" "$cs"
    [ ! -e "$state/child.rtt.approved" ] &&
        [ ! -L "$state/child.rtt.approved" ] &&
        [ ! -s "$state/flow.rtt.csv" ] &&
        [ ! -e "$state/child.0.owner" ] &&
        [ ! -e "$state/flow.0.csv" ] || fail late_child_executed
    snapshot after-late-exit || fail late_after_snapshot
    ip addr del 10.98.99.1/30 dev br-lan || fail del_alias6
    alias6=0
    ip addr del 10.99.99.1/30 dev br-lan || fail del_alias5
    alias5=0
    echo 'contained_late_child_no_exec=passed'
    exit 0
fi

if [ "${4:-}" = transport ]; then
    # Host-side localhost SSH fault orchestrator drives only this one case.
    # Keep the setup SSH session open so the transaction cannot be mistaken
    # for a detached-process survival proof.
    trial=${5:-}
    [ "${#trial}" -eq 32 ] || fail transport_trial
    case "$trial" in *[!0-9a-f]*) fail transport_trial;; esac
    new_case "$trial"
    prepared || fail transport_prepare
    : > "$pause_after"
    : > "$out/host.ready"
    i=0
    until [ -f "$out/host.reap" ]; do
        i=$((i+1)); [ "$i" -le 150 ] || fail transport_host_timeout
        sleep 1
    done
    wait "$txn_pid" 2>/dev/null || :
    gone "$txn_pid" "$txn_start" || fail transport_txn_lingering
    : > "$out/host.reaped"
    i=0
    until [ -f "$out/host.done" ]; do
        i=$((i+1)); [ "$i" -le 20 ] || fail transport_host_done_timeout
        sleep 1
    done
    terminal && service_absent && gone "$txn_pid" "$txn_start" ||
        fail transport_terminal
    snapshot terminal || fail transport_snapshot
    printf '%s\n' "$boot $trial vm_mock_only" > "$state/storage.prune.done" ||
        fail transport_vm_prune
    chmod 0600 "$state/storage.prune.done" || fail transport_vm_prune_mode
    ip addr del 10.98.99.1/30 dev br-lan || fail transport_del_alias6
    alias6=0
    ip addr del 10.99.99.1/30 dev br-lan || fail transport_del_alias5
    alias5=0
    echo 'transport_terminal_and_network_restored=passed'
    exit 0
fi

new_case 10101010101010101010101010101010
prepared || fail first_prepare
snapshot prepared || fail prepared_snapshot
kill_txn
if commit; then fail dead_owner_commit_passed; fi
expect_no_launch || fail dead_owner_launched
snapshot dead-before-commit || fail dead_snapshot
finish_case
echo 'dead_owner_prepare_commit=passed'

new_case 20202020202020202020202020202020
prepared || fail second_prepare
: > "$pause_after"
commit & commit_pid=$!
wait_for after_approval test -f "$state/commit.after-approval.entered"
snapshot approved || fail approved_snapshot
kill_txn
rm "$pause_after" || fail release_approval
if wait "$commit_pid"; then fail dead_owner_launch_passed; fi
expect_no_launch || fail dead_owner_late_launch
finish_case
echo 'dead_owner_commit_launch=passed'

new_case 30303030303030303030303030303030
prepared || fail third_prepare
: > "$pause_before"
commit & commit_pid=$!
wait_for before_approval test -f "$state/commit.before-approval.entered"
"$stage/guard.sh" stop root "$trial" > "$out/$trial-early-stop.out" \
    2> "$out/$trial-early-stop.err" || fail early_stop
rm "$pause_before" || fail release_before
if wait "$commit_pid"; then fail stop_before_commit_passed; fi
expect_no_launch || fail stop_before_commit_launched
finish_case
echo 'health_stop_before_commit=passed'

new_case 40404040404040404040404040404040
prepared || fail fourth_prepare
sleep 7
if commit; then fail expired_lease_passed; fi
expect_no_launch || fail expired_lease_launched
finish_case
echo 'six_second_lease_expired=passed'

new_case 50505050505050505050505050505050
prepared || fail fifth_prepare
watch_timeline & timeline_pid=$!
commit || fail commit_first
kill -TERM "$timeline_pid" 2>/dev/null || :
wait "$timeline_pid" 2>/dev/null || :
timeline_pid=
[ -f "$state/launch.ready" ] && [ -f "$state/launch.target" ] ||
    fail commit_first_receipt
owner && [ ! -e "$state/stop.request" ] && [ ! -e "$state/quarantine" ] ||
    fail commit_lost_transaction
stop_started=$(awk '{printf "%.0f\n", $1*1000000000}' /proc/uptime) || fail stop_clock
"$stage/guard.sh" stop root "$trial" > "$out/$trial-health-stop.out" \
    2> "$out/$trial-health-stop.err" || fail post_commit_stop
stop_ended=$(awk '{printf "%.0f\n", $1*1000000000}' /proc/uptime) || fail stop_clock
num "$stop_started" && num "$stop_ended" &&
    [ "$((stop_ended-stop_started))" -le 10000000000 ] || fail stop_too_slow
if wait "$txn_pid"; then fail stopped_transaction_success; fi
[ ! -e "$state/transact.receipt" ] && [ ! -L "$state/transact.receipt" ] ||
    fail aborted_transaction_receipt
snapshot health-stopped || fail health_snapshot
finish_case
echo 'health_stop_after_commit=passed'

ip addr del 10.98.99.1/30 dev br-lan || fail del_alias6
alias6=0
ip addr del 10.99.99.1/30 dev br-lan || fail del_alias5
alias5=0
[ "$(ip -4 -o addr show dev br-lan)" = "$baseline_addr" ] &&
    [ "$(ip -4 route get 192.168.1.2 from 192.168.1.1)" = "$baseline_route" ] &&
    [ "$(readlink /sys/class/net/eth0/master)" = "$baseline_master" ] || fail network_restore
echo 'grouped_vm_network_restored=passed'
echo 'grouped_vm=passed'

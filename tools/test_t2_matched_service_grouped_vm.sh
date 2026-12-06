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
trial=; stage=; state=; service=; txn_pid=; txn_start=
alias6=0; alias5=0; timeline_pid=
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
    for receipt_name in watch.ready child.0.owner child.rtt.owner; do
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
    rm -f "$pause_before" "$pause_after" "$pause_disarm"
    if [ "$rc" -ne 0 ]; then
        [ -z "$trial" ] || snapshot failure
        if [ -n "$timeline_pid" ]; then
            logread -l 200 2>&1 | head -c 65536 > "$out/$trial-procd-stderr-tail.txt" || :
        fi
        echo 'grouped_vm=failed; evidence retained' >&2
    fi
    # A failed case retains aliases and all receipts for diagnosis.
    if [ "$rc" -eq 0 ]; then
        [ "$alias6" -eq 0 ] && [ "$alias5" -eq 0 ] || rc=1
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
 clock) awk '{printf "%.0f\n", $1*1000000000}' /proc/uptime; exit;;
 probe) printf '# ready=1 arm=A epochs=600 rate_pps=20 payload_bytes=64 ifindex=%s load_start_mono_ns=%s\n' "$4" "$5";;
 tx) printf '# ready=1 role=tx arm=A path=0 epochs=%s ifindex=%s\n' "$7" "$4";;
 *) exit 2;;
esac
exec sleep 30
MOCK
chmod 0700 "$mock" || fail mock_mode
mock_sha=$(sha256sum "$mock"); mock_sha=${mock_sha%% *}
new_case() {
    trial=$1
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
    "$stage/guard.sh" transact root "$trial" > "$out/$trial-transact.out" \
        2> "$out/$trial-transact.err" & txn_pid=$!
    wait_for owner owner
    read -r ob on orole op os < "$state/transact.owner" || fail owner_read
    [ "$op" = "$txn_pid" ] || fail owner_pid
    txn_start=$os
    snapshot owner || fail owner_snapshot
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
    terminal && service_absent && gone "$txn_pid" "$txn_start" || fail terminal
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

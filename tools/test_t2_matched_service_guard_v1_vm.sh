#!/bin/sh
# SOURCE ONLY. Initial disposable OpenWrt QEMU procd lifecycle fixture.
# This is incomplete until all cases in t2-matched-service-guard-v1-vm-plan.md
# are implemented and reviewed. Never run on a T2 device.
set -eu
umask 077
guard_src=$1
init_src=$2
root_init_src=$3
fifo_depth=$4
out=$5
sentinel=/tmp/wmesh-disposable-vm-authorized
boot=$(cat /proc/sys/kernel/random/boot_id) || exit 2
trial_a=11223344556677889900aabbccddeeff
trial_b=223344556677889900aabbccddeeff11
trial_c=3344556677889900aabbccddeeff1122
trial_d=44556677889900aabbccddeeff112233
trial_e=556677889900aabbccddeeff11223344
trial_f=6677889900aabbccddeeff1122334455
trial_g=77889900aabbccddeeff112233445566
trial_h=889900aabbccddeeff11223344556677
trial_i=9900aabbccddeeff1122334455667788
trial_j=aabbccddeeff00112233445566778899
trial_k=bbccddeeff00112233445566778899aa
trial_l=ccddeeff00112233445566778899aabb
created6=0
created5=0
root_alias6=0
root_alias5=0
pause_receipt=/tmp/wmesh-matched-service-v1-vm-pause-before-receipt
pause_final=/tmp/wmesh-matched-service-v1-vm-pause-before-launch-final
pause_initial=/tmp/wmesh-matched-service-v1-vm-pause-before-initial
block_output=/tmp/wmesh-matched-service-v1-vm-block-output
term_resistant=/tmp/wmesh-matched-service-v1-vm-term-resistant

fail() { printf 'vm_fixture_error=%s\n' "$1" >&2; exit 2; }
num() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
pair() {
    num "$1" && [ -r "/proc/$1/stat" ] || return 1
    line=$(cat "/proc/$1/stat") || return 1
    case "$line" in "$1 "*') '*) :;; *) return 1;; esac
    tail=${line##*) }
    set -- $tail
    [ "$#" -ge 20 ] || return 1
    code=$1; shift 19
    num "$1" && printf '%s %s\n' "$code" "$1"
}
gone() {
    num "$1" && num "$2" || return 1
    [ -e "/proc/$1" ] || return 0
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
    [ "$actual" = "$2" ] && [ "$code" != Z ] && [ "$code" != X ]
}
wait_for() {
    label=$1; shift
    attempt=0
    until "$@"; do
        attempt=$((attempt + 1))
        [ "$attempt" -le 20 ] || fail "$label"
        sleep 1
    done
}
owner_receipt() {
    [ -f "$1" ] && [ ! -L "$1" ] &&
        [ "$(stat -c '%u:%a' "$1")" = 0:600 ] || return 1
    read -r receipt_boot receipt_nonce receipt_pid receipt_start < "$1" || return 1
    [ "$receipt_boot" = "$boot" ] && [ "$receipt_nonce" = "$2" ] &&
        num "$receipt_pid" && num "$receipt_start"
}
service_absent() {
    listing=$(ubus -S call service list "{\"name\":\"$service\"}") || return 1
    [ "$listing" = '{}' ]
}
fixture_guard() {
    [ "$(id -u)" = 0 ] && grep -qi openwrt /etc/os-release &&
    [ -f "$sentinel" ] && [ ! -L "$sentinel" ] &&
    [ "$(stat -c '%u:%a' "$sentinel")" = 0:600 ] &&
    [ "$(cat "$sentinel")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] &&
    [ ! -e /sys/class/net/eth5 ] &&
    [ ! -e /sys/class/net/wmbhsta0 ] &&
    [ ! -e /sys/class/net/wmbhsta1 ] &&
    { cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null |
      tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; } &&
    ls /sys/bus/virtio/devices/virtio* >/dev/null 2>&1 &&
    [ -f "$guard_src" ] && [ -f "$init_src" ] &&
    [ -f "$root_init_src" ] && [ -x "$fifo_depth" ] &&
    command -v yes >/dev/null 2>&1 &&
    command -v mkfifo >/dev/null 2>&1 &&
    command -v jsonfilter >/dev/null 2>&1 &&
    command -v flock >/dev/null 2>&1 &&
    [ ! -e "$out" ] || fail qemu_sentinel_or_input
}
cleanup() {
    exit_rc=$1
    set +e
    # A failed case retains every state receipt. Never remove VM interfaces
    # while an exact service/child exit remains unknown.
    [ ! -e "$pause_receipt" ] || rm -f "$pause_receipt"
    [ ! -e "$pause_final" ] || rm -f "$pause_final"
    [ ! -e "$pause_initial" ] || rm -f "$pause_initial"
    [ ! -e "$block_output" ] || rm -f "$block_output"
    [ ! -e "$term_resistant" ] || rm -f "$term_resistant"
    success_flag=
    flag_mode=$(stat -c '%u:%a' "$out/all-terminal.flag" 2>/dev/null) || flag_mode=unreadable
    if [ "$exit_rc" -eq 0 ] && [ -f "$out/all-terminal.flag" ] &&
       [ ! -L "$out/all-terminal.flag" ] &&
       [ "$flag_mode" = 0:600 ]; then
        success_flag=$(cat "$out/all-terminal.flag") || success_flag=
    fi
    current_addr=$(ip -4 -o addr show dev br-lan) || current_addr=unreadable
    current_route=$(ip -4 route get 192.168.1.2 from 192.168.1.1) || current_route=unreadable
    if [ "$success_flag" = verified ] &&
       [ "$root_alias6" = 0 ] && [ "$root_alias5" = 0 ] &&
       [ "$created6" = 0 ] && [ "$created5" = 0 ] &&
       [ ! -e /sys/class/net/wmbhsta0 ] &&
       [ ! -e /sys/class/net/wmbhsta1 ] &&
       [ "$current_addr" = "${baseline_addr:-unknown}" ] &&
       [ "$current_route" = "${baseline_route:-unknown}" ]; then
        return 0
    fi
    unverified_success=0
    [ "$exit_rc" -ne 0 ] || unverified_success=1
    unresolved=0
    [ ! -d "$out" ] || mkdir -m 0700 "$out/failure-snapshot" 2>/dev/null
    for role in relay root; do
        if [ "$role" = relay ]; then
            trials="$trial_a $trial_b $trial_c $trial_d $trial_f $trial_g $trial_i $trial_j $trial_k $trial_l"
        else
            trials="$trial_e $trial_h"
        fi
        for trial in $trials; do
            state=/tmp/run/wmesh-matched-service-v1-$role-$trial
            stage=/tmp/wmesh-matched-service-v1-$role-$trial
            service=wmesh-matched-service-v1-$role-$trial-watch
            if [ -d "$out/failure-snapshot" ]; then
                snapshot=$out/failure-snapshot/$role-$trial
                mkdir -m 0700 "$snapshot" 2>/dev/null
                ubus -S call service list "{\"name\":\"$service\"}" > "$snapshot/service-before.json" 2> "$snapshot/service-before.err"
                if [ -d "$state" ]; then
                    for receipt_file in "$state"/boot "$state"/nonce "$state"/deadline \
                        "$state"/stop.request "$state"/stopped "$state"/disarmed \
                        "$state"/quarantine "$state"/watch.* "$state"/child.*.owner \
                        "$state"/exit.*.status "$state"/launch.*.intent; do
                        [ ! -f "$receipt_file" ] || cp "$receipt_file" "$snapshot/" 2>/dev/null
                    done
                fi
            fi
            if [ -d "$state" ]; then
                if [ -x "$stage/guard.sh" ]; then
                    "$stage/guard.sh" stop "$role" "$trial" > "$out/failure-$role-$trial-stop.txt" 2>&1 &&
                    "$stage/guard.sh" verify "$role" "$trial" > "$out/failure-$role-$trial-verify.txt" 2>&1 &&
                    "$stage/guard.sh" disarm "$role" "$trial" > "$out/failure-$role-$trial-disarm.txt" 2>&1
                    [ "$?" -eq 0 ] || unresolved=1
                else
                    unresolved=1
                fi
            fi
            if [ -d "$state" ]; then
                [ -f "$state/disarmed" ] && [ -f "$state/stopped" ] &&
                    [ ! -e "$state/quarantine" ] || unresolved=1
                for receipt_file in "$state"/watch.initial "$state"/watch.ready \
                    "$state"/watch.pre-stop "$state"/watch.post-stop \
                    "$state"/child.*.owner; do
                    [ -e "$receipt_file" ] || continue
                    if owner_receipt "$receipt_file" "$trial"; then
                        gone "$receipt_pid" "$receipt_start" || unresolved=1
                    else
                        unresolved=1
                    fi
                done
                for intent in "$state"/launch.*.intent; do
                    [ -e "$intent" ] || continue
                    band=${intent##*/launch.}; band=${band%.intent}
                    [ -f "$state/child.$band.owner" ] || unresolved=1
                done
            fi
            listing=$(ubus -S call service list "{\"name\":\"$service\"}" 2>/dev/null)
            [ "$?" -eq 0 ] && [ "$listing" = '{}' ] || unresolved=1
        done
    done
    if [ -n "${holder_pid:-}" ] && [ -n "${holder_start:-}" ] &&
       live "$holder_pid" "$holder_start"; then
        kill -TERM "$holder_pid" 2>/dev/null || :
    fi
    if [ -n "${reused_pid:-}" ] && [ -n "${reused_start:-}" ] &&
       live "$reused_pid" "$reused_start"; then
        kill -TERM "$reused_pid" 2>/dev/null || :
    fi
    if [ -n "${foreign_pid:-}" ] && [ -n "${foreign_start:-}" ] &&
       live "$foreign_pid" "$foreign_start"; then
        kill -TERM "$foreign_pid" 2>/dev/null || :
    fi
    if [ -n "${blocked_pid:-}" ] && [ -n "${blocked_start:-}" ] &&
       live "$blocked_pid" "$blocked_start"; then
        kill -TERM "$blocked_pid" 2>/dev/null || :
    fi
    for identity in holder reused foreign blocked; do
        eval 'check_pid=${'"$identity"'_pid:-}; check_start=${'"$identity"'_start:-}'
        [ -n "$check_pid" ] && [ -n "$check_start" ] || continue
        attempt=0
        until gone "$check_pid" "$check_start"; do
            attempt=$((attempt + 1))
            [ "$attempt" -le 3 ] || { unresolved=1; break; }
            sleep 1
        done
    done
    if [ "$unresolved" -ne 0 ]; then
        printf 'failure_quarantine=unresolved_exact_process_or_service\n' >&2
        [ ! -d "$out" ] || printf 'unresolved\n' > "$out/failure-quarantine.txt"
        return 2
    fi
    [ "$root_alias6" = 0 ] || ip addr del 10.98.99.1/30 dev br-lan >/dev/null 2>&1 || unresolved=1
    [ "$root_alias5" = 0 ] || ip addr del 10.99.99.1/30 dev br-lan >/dev/null 2>&1 || unresolved=1
    [ "$created6" = 0 ] || ip link del wmbhsta0 >/dev/null 2>&1 || unresolved=1
    [ "$created5" = 0 ] || ip link del wmbhsta1 >/dev/null 2>&1 || unresolved=1
    if [ "$unresolved" -eq 0 ]; then
        [ ! -d "$out" ] || printf 'exact-terminal-and-network-cleaned\n' > "$out/failure-cleanup.txt"
    else
        [ ! -d "$out" ] || printf 'network-cleanup-unresolved\n' > "$out/failure-quarantine.txt"
        return 2
    fi
    [ "$unverified_success" -eq 0 ] || return 2
    return 0
}
fixture_guard
trap 'rc=$?; trap - EXIT INT TERM; cleanup "$rc"; cleanup_rc=$?; if [ "$rc" -eq 0 ] && [ "$cleanup_rc" -ne 0 ]; then rc=$cleanup_rc; fi; exit "$rc"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
mkdir -m 0700 "$out"
baseline_addr=$(ip -4 -o addr show dev br-lan) || fail baseline_address
baseline_route=$(ip -4 route get 192.168.1.2 from 192.168.1.1) || fail baseline_route
ip link add wmbhsta0 type veth peer name matched6p || fail veth6
created6=1
ip link add wmbhsta1 type veth peer name matched5p || fail veth5
created5=1
ip addr add 10.98.99.2/30 dev wmbhsta0 || fail address6
ip addr add 10.99.99.2/30 dev wmbhsta1 || fail address5
ip link set wmbhsta0 up || fail link6
ip link set wmbhsta1 up || fail link5
idx6=$(cat /sys/class/net/wmbhsta0/ifindex) || fail ifindex6
idx5=$(cat /sys/class/net/wmbhsta1/ifindex) || fail ifindex5
num "$idx6" && num "$idx5" || fail ifindex_shape

mock=$out/mock-udp
cat > "$mock" <<'MOCK'
#!/bin/sh
set -eu
case "$1" in
    rx)
        case "$2:$3" in A:6|C:5|C:6) :;; *) exit 2;; esac
        printf '# ready=1 role=rx arm=%s path=%s epochs=%s ifindex=%s\n' "$2" "$3" "$6" "$5"
        [ ! -e /tmp/wmesh-matched-service-v1-vm-block-output ] || exec yes x
        if [ -e /tmp/wmesh-matched-service-v1-vm-term-resistant ]; then
            trap '' TERM
        fi;;
    clock) awk '{printf "%.0f\n", $1 * 1000000000}' /proc/uptime; exit;;
    probe)
        [ "$2" = A ] || exit 2
        printf '# ready=1 arm=A epochs=600 rate_pps=20 payload_bytes=64 ifindex=%s load_start_mono_ns=%s\n' "$4" "$5";;
    tx)
        [ "$2" = A ] || exit 2
        printf '# ready=1 role=tx arm=A path=0 epochs=%s ifindex=%s\n' "$7" "$4";;
    *) exit 2;;
esac
exec sleep 30
MOCK
chmod 0700 "$mock"
mock_sum=$(sha256sum "$mock") || fail mock_sha
mock_sum=${mock_sum%% *}

prepare() {
    trial=$1
    arm_code=${2:-A}
    stage=/tmp/wmesh-matched-service-v1-relay-$trial
    state=/tmp/run/wmesh-matched-service-v1-relay-$trial
    service=wmesh-matched-service-v1-relay-$trial-watch
    [ ! -e "$stage" ] && [ ! -e "$state" ] && service_absent || fail prior_case_state
    mkdir -m 0700 "$stage" || fail stage_create
    sed "s/^expected_sha=.*/expected_sha=$mock_sum/" "$guard_src" > "$stage/guard.sh" || fail guard_copy
    sed "s/@TRIAL@/$trial/g" "$init_src" > "$stage/$service" || fail init_copy
    cp "$mock" "$stage/t2-matched-service-udp" || fail mock_copy
    chmod 0755 "$stage/guard.sh" "$stage/$service" "$stage/t2-matched-service-udp"
    [ "$(sha256sum "$stage/t2-matched-service-udp" | cut -d' ' -f1)" = "$mock_sum" ] || fail mock_stage_sha
    "$stage/guard.sh" preflight relay "$trial" "$boot" "$trial" "$idx5" "$idx6" "$arm_code" 100000000 100 > "$out/$trial-preflight.txt" || fail preflight
}
arm() {
    "$stage/guard.sh" arm relay "$trial" "$boot" "$trial" "$idx5" "$idx6" "$arm_code" 100000000 100 > "$out/$trial-arm.txt" || fail arm
    owner_receipt "$state/watch.ready" "$trial" && live "$receipt_pid" "$receipt_start" || fail watch_identity
    watch_pid=$receipt_pid; watch_start=$receipt_start
    owner_receipt "$state/child.6.owner" "$trial" && live "$receipt_pid" "$receipt_start" || fail child_identity
    child_pid=$receipt_pid; child_start=$receipt_start
}
finish_case() {
    "$stage/guard.sh" stop relay "$trial" > "$out/$trial-stop.txt" || fail stop
    "$stage/guard.sh" verify relay "$trial" > "$out/$trial-verify.txt" || fail verify
    "$stage/guard.sh" disarm relay "$trial" > "$out/$trial-disarm.txt" || fail disarm
    service_absent && gone "$watch_pid" "$watch_start" &&
        gone "$child_pid" "$child_start" &&
        [ -f "$state/disarmed" ] && [ ! -e "$state/quarantine" ] || fail terminal_proof
}
archive_procd_generation() {
    label=$1
    dir=$out/$trial-pilot-generations
    [ -d "$dir" ] || mkdir -m 0700 "$dir" || fail generation_dir
    if [ "$label" = B ]; then
        gone "$old_pid" "$old_start" || fail generation_prior_live
        printf '%s %s\n' "$old_pid" "$old_start" > "$dir/B.prior-exit" || fail generation_prior_archive
        archive_prior_stat B "$old_pid"
    elif [ "$label" = C ]; then
        gone "$old_pid" "$old_start" && gone "$middle_pid" "$middle_start" || fail generation_prior_live
        printf '%s %s\n%s %s\n' "$old_pid" "$old_start" "$middle_pid" "$middle_start" \
            > "$dir/C.prior-exit" || fail generation_prior_archive
        archive_prior_stat C "$old_pid"
        archive_prior_stat C "$middle_pid"
    fi
    listing=$(ubus -S call service list "{\"name\":\"$service\"}") || fail generation_service_read
    printf '%s\n' "$listing" > "$dir/$label.service.json" || fail generation_service_archive
    procd_pid=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.pid") || fail generation_pid_read
    num "$procd_pid" || fail generation_pid_shape
    procd_pair=$(pair "$procd_pid") || fail generation_proc_read
    read -r procd_state procd_start <<EOF
$procd_pair
EOF
    live "$procd_pid" "$procd_start" || fail generation_proc_not_live
    cat "/proc/$procd_pid/stat" > "$dir/$label.proc.stat" || fail generation_proc_archive
    owner_receipt "$state/watch.ready" "$trial" &&
        [ "$receipt_pid" = "$procd_pid" ] &&
        [ "$receipt_start" = "$procd_start" ] || fail generation_receipt_mismatch
    cp "$state/watch.ready" "$dir/$label.watch.ready" || fail generation_receipt_archive
    printf '%s %s %s %s\n' "$boot" "$trial" "$procd_pid" "$procd_start" \
        >> "$dir/procd-generations.txt" || fail generation_history_archive
    printf '%s %s %s %s\n' "$boot" "$trial" "$receipt_pid" "$receipt_start" \
        >> "$dir/watcher-history.txt" || fail watcher_history_archive
}
archive_prior_stat() {
    stat_label=$1; stat_pid=$2
    if [ -e "/proc/$stat_pid" ]; then
        [ -r "/proc/$stat_pid/stat" ] || fail generation_prior_stat_unreadable
        cat "/proc/$stat_pid/stat" > "$dir/$stat_label.prior.$stat_pid.stat" || fail generation_prior_stat
    else
        printf 'absent\n' > "$dir/$stat_label.prior.$stat_pid.stat" || fail generation_prior_stat
    fi
}

prepare "$trial_a"
arm
finish_case
echo 'normal_stop=passed'

prepare "$trial_g" C
arm
owner_receipt "$state/child.5.owner" "$trial" && live "$receipt_pid" "$receipt_start" || fail second_receiver_identity
second_pid=$receipt_pid; second_start=$receipt_start
grep -qx "# ready=1 role=rx arm=C path=5 epochs=100 ifindex=$idx5" "$state/flow.5.csv" || fail second_receiver_ready
grep -qx "# ready=1 role=rx arm=C path=6 epochs=100 ifindex=$idx6" "$state/flow.6.csv" || fail first_receiver_ready
finish_case
gone "$second_pid" "$second_start" || fail second_receiver_lingering
echo 'normal_c_two_receivers=passed'

prepare "$trial_b"
arm
archive_procd_generation A
kill -KILL "$watch_pid" || fail watcher_kill
old_pid=$watch_pid; old_start=$watch_start
respawned() {
    owner_receipt "$state/watch.ready" "$trial" &&
        [ "$receipt_pid" != "$old_pid" ] &&
        live "$receipt_pid" "$receipt_start" &&
        gone "$old_pid" "$old_start" &&
        [ -f "$state/stopped" ] && [ ! -e "$state/quarantine" ] &&
        gone "$child_pid" "$child_start"
}
wait_for respawn_cleanup respawned
watch_pid=$receipt_pid; watch_start=$receipt_start
archive_procd_generation B
middle_pid=$watch_pid; middle_start=$watch_start
kill -KILL "$middle_pid" || fail second_watcher_kill
second_respawned() {
    owner_receipt "$state/watch.ready" "$trial" &&
        [ "$receipt_pid" != "$middle_pid" ] &&
        live "$receipt_pid" "$receipt_start" &&
        gone "$middle_pid" "$middle_start"
}
wait_for second_respawn second_respawned
watch_pid=$receipt_pid; watch_start=$receipt_start
archive_procd_generation C
gone "$old_pid" "$old_start" && gone "$middle_pid" "$middle_start" || fail generation_exit
finish_case
cp "$state/watch.initial" "$out/$trial-pilot-generations/watch.initial" || fail generation_initial_archive
cp "$state/watch.ready" "$out/$trial-pilot-generations/watch.ready" || fail generation_ready_archive
cp "$state/watch.pre-stop" "$out/$trial-pilot-generations/watch.pre-stop" || fail generation_prestop_archive
cp "$state/watch.post-stop" "$out/$trial-pilot-generations/watch.post-stop" || fail generation_final_archive
cp "$state/child.6.owner" "$out/$trial-pilot-generations/child.6.owner" || fail generation_child_archive
for terminal_file in stopped disarmed; do
    [ -f "$state/$terminal_file" ] && [ ! -L "$state/$terminal_file" ] || fail generation_terminal_marker
    cp "$state/$terminal_file" "$out/$trial-pilot-generations/$terminal_file" || fail generation_terminal_archive
done
[ ! -e "$state/active" ] && [ ! -L "$state/active" ] || fail generation_active_left
[ ! -e "$state/quarantine" ] && [ ! -L "$state/quarantine" ] || fail generation_quarantine_left
printf 'active=absent\nquarantine=absent\nstopped=present\ndisarmed=present\n' \
    > "$out/$trial-pilot-generations/terminal-markers.txt" || fail generation_marker_archive
[ -d "$stage" ] && [ ! -L "$stage" ] && [ "$(stat -c '%u:%a' "$stage")" = 0:700 ] || fail generation_stage_identity
printf '%s 0:700\n' "$stage" > "$out/$trial-pilot-generations/terminal-stage.txt" || fail generation_stage_archive
ubus -S call service list "{\"name\":\"$service\"}" \
    > "$out/$trial-pilot-generations/terminal-service.json" || fail generation_service_archive
[ "$(cat "$out/$trial-pilot-generations/terminal-service.json")" = '{}' ] || fail generation_service_terminal
printf '%s %s\n' "$old_pid" "$old_start" > "$out/$trial-pilot-generations/exact-exits.txt" || fail generation_exit_archive
printf '%s %s\n' "$middle_pid" "$middle_start" >> "$out/$trial-pilot-generations/exact-exits.txt" || fail generation_exit_archive
printf '%s %s\n' "$watch_pid" "$watch_start" >> "$out/$trial-pilot-generations/exact-exits.txt" || fail generation_exit_archive
printf '%s %s\n' "$child_pid" "$child_start" >> "$out/$trial-pilot-generations/exact-exits.txt" || fail generation_exit_archive
while read -r terminal_pid terminal_start; do
    gone "$terminal_pid" "$terminal_start" || fail generation_terminal_proc
    if [ -e "/proc/$terminal_pid" ]; then
        [ -r "/proc/$terminal_pid/stat" ] || fail generation_terminal_proc_unreadable
        cat "/proc/$terminal_pid/stat" \
            > "$out/$trial-pilot-generations/terminal.$terminal_pid.stat" || fail generation_terminal_proc_archive
    else
        printf 'absent\n' > "$out/$trial-pilot-generations/terminal.$terminal_pid.stat" || fail generation_terminal_proc_archive
    fi
done < "$out/$trial-pilot-generations/exact-exits.txt"
test "$(wc -l < "$out/$trial-pilot-generations/procd-generations.txt")" -eq 3 || fail generation_count
echo 'watcher_respawn=passed'
echo 'pilot_three_generation_archive=passed'

# Pause the child before its identity receipt. A respawned watcher must refuse
# terminal verification until that exact child exits after the pause releases.
prepare "$trial_c"
: > "$pause_receipt"
"$stage/guard.sh" arm relay "$trial" "$boot" "$trial" "$idx5" "$idx6" A 100000000 100 \
    > "$out/$trial-arm-pre-receipt.txt" 2>&1 & arm_pid=$!
pre_receipt_paused() {
    [ -f "$state/pause.6.entered" ] && [ -f "$state/launch.6.intent" ] &&
        [ ! -e "$state/child.6.owner" ] &&
        owner_receipt "$state/watch.ready" "$trial" &&
        live "$receipt_pid" "$receipt_start"
}
wait_for pre_receipt_pause pre_receipt_paused
old_pid=$receipt_pid; old_start=$receipt_start
kill -KILL "$old_pid" || fail pre_receipt_watcher_kill
pre_receipt_quarantined() {
    owner_receipt "$state/watch.ready" "$trial" &&
        [ "$receipt_pid" != "$old_pid" ] &&
        live "$receipt_pid" "$receipt_start" &&
        gone "$old_pid" "$old_start" &&
        [ -f "$state/quarantine" ] && [ -f "$state/stop.request" ] &&
        [ ! -e "$state/stopped" ]
}
wait_for pre_receipt_quarantine pre_receipt_quarantined
if "$stage/guard.sh" verify relay "$trial" > "$out/$trial-premature-verify.txt" 2>&1; then
    fail missing_receipt_false_terminal
fi
rm "$pause_receipt"
pre_receipt_drained() {
    [ -f "$state/stopped" ] && [ ! -e "$state/quarantine" ] &&
        owner_receipt "$state/child.6.owner" "$trial" &&
        gone "$receipt_pid" "$receipt_start"
}
wait_for pre_receipt_drain pre_receipt_drained
owner_receipt "$state/watch.ready" "$trial" || fail respawn_receipt
watch_pid=$receipt_pid; watch_start=$receipt_start
owner_receipt "$state/child.6.owner" "$trial" || fail late_child_receipt
child_pid=$receipt_pid; child_start=$receipt_start
if wait "$arm_pid"; then fail pre_receipt_arm_false_success; fi
finish_case
[ ! -s "$state/flow.6.csv" ] || fail late_mock_exec_after_stop
echo 'late_child_receipt=passed'

# An externally stopped watcher must not allow stop/verify to report success.
prepare "$trial_d"
arm
kill -STOP "$watch_pid" || fail watcher_stop_signal
if "$stage/guard.sh" stop relay "$trial" > "$out/$trial-stop-while-stopped.txt" 2>&1; then
    fail stopped_watcher_false_terminal
fi
[ -f "$state/stop.request" ] && [ ! -e "$state/stopped" ] || fail stopped_watcher_state
live "$watch_pid" "$watch_start" || fail stopped_watcher_identity
kill -CONT "$watch_pid" || fail watcher_resume
finish_case
echo 'stopped_watcher_recovery=passed'

# Root launch acknowledgement must lose to a stop request committed while
# the VM-only final pause is active. The mock never transmits a packet.
ip addr add 10.98.99.1/30 dev br-lan || fail root_alias6
root_alias6=1
ip addr add 10.99.99.1/30 dev br-lan || fail root_alias5
root_alias5=1
trial=$trial_e
stage=/tmp/wmesh-matched-service-v1-root-$trial
state=/tmp/run/wmesh-matched-service-v1-root-$trial
service=wmesh-matched-service-v1-root-$trial-watch
[ ! -e "$stage" ] && [ ! -e "$state" ] && service_absent || fail root_prior_state
mkdir -m 0700 "$stage" || fail root_stage
sed -e "s/^expected_sha=.*/expected_sha=$mock_sum/" \
    -e "s/^expected_rtt_sha=.*/expected_rtt_sha=$mock_sum/" \
    "$guard_src" > "$stage/guard.sh" || fail root_guard_copy
sed "s/@TRIAL@/$trial/g" "$root_init_src" > "$stage/$service" || fail root_init_copy
cp "$mock" "$stage/t2-matched-service-udp" || fail root_mock_copy
cp "$mock" "$stage/t2-matched-service-icmp-rtt" || fail root_rtt_mock_copy
chmod 0755 "$stage/guard.sh" "$stage/$service" \
    "$stage/t2-matched-service-udp" "$stage/t2-matched-service-icmp-rtt"
root_index=$(cat /sys/class/net/br-lan/ifindex) || fail root_ifindex
"$stage/guard.sh" arm root "$trial" "$boot" "$trial" "$root_index" "$root_index" A 100000000 100 \
    > "$out/$trial-arm.txt" || fail root_arm
owner_receipt "$state/watch.ready" "$trial" && live "$receipt_pid" "$receipt_start" || fail root_watcher_identity
watch_pid=$receipt_pid; watch_start=$receipt_start
now=$("$stage/t2-matched-service-udp" clock) || fail root_clock
num "$now" || fail root_clock_shape
target=$((now + 15000000000))
: > "$pause_final"
"$stage/guard.sh" launch root "$trial" "$target" > "$out/$trial-launch.txt" 2>&1 & launch_pid=$!
final_paused() { [ -f "$state/launch.final.pause.entered" ]; }
wait_for final_launch_pause final_paused
owner_receipt "$state/child.rtt.owner" "$trial" && live "$receipt_pid" "$receipt_start" || fail root_rtt_identity
rtt_pid=$receipt_pid; rtt_start=$receipt_start
owner_receipt "$state/child.0.owner" "$trial" && live "$receipt_pid" "$receipt_start" || fail root_tx_identity
tx_pid=$receipt_pid; tx_start=$receipt_start
"$stage/guard.sh" stop root "$trial" > "$out/$trial-stop.txt" 2>&1 & stop_pid=$!
stop_requested() { [ -f "$state/stop.request" ]; }
wait_for root_stop_request stop_requested
rm "$pause_final"
if wait "$launch_pid"; then fail launch_after_stop_false_success; fi
wait "$stop_pid" || fail root_stop
"$stage/guard.sh" verify root "$trial" > "$out/$trial-verify.txt" || fail root_verify
"$stage/guard.sh" disarm root "$trial" > "$out/$trial-disarm.txt" || fail root_disarm
service_absent && gone "$watch_pid" "$watch_start" &&
    gone "$rtt_pid" "$rtt_start" && gone "$tx_pid" "$tx_start" &&
    [ -f "$state/disarmed" ] && [ ! -e "$state/quarantine" ] || fail root_terminal
[ "$(grep -c '^tx,' "$state/flow.0.csv" || :)" = 0 ] || fail root_tx_after_stop
echo 'stop_launch_serialized=passed'

# In the opposite order, launch acknowledges first, then stop must still drain
# both exact root children before terminal verification.
trial=$trial_h
stage=/tmp/wmesh-matched-service-v1-root-$trial
state=/tmp/run/wmesh-matched-service-v1-root-$trial
service=wmesh-matched-service-v1-root-$trial-watch
[ ! -e "$stage" ] && [ ! -e "$state" ] && service_absent || fail root_second_prior_state
mkdir -m 0700 "$stage" || fail root_second_stage
sed -e "s/^expected_sha=.*/expected_sha=$mock_sum/" \
    -e "s/^expected_rtt_sha=.*/expected_rtt_sha=$mock_sum/" \
    "$guard_src" > "$stage/guard.sh" || fail root_second_guard
sed "s/@TRIAL@/$trial/g" "$root_init_src" > "$stage/$service" || fail root_second_init
cp "$mock" "$stage/t2-matched-service-udp" || fail root_second_udp
cp "$mock" "$stage/t2-matched-service-icmp-rtt" || fail root_second_rtt
chmod 0755 "$stage/guard.sh" "$stage/$service" \
    "$stage/t2-matched-service-udp" "$stage/t2-matched-service-icmp-rtt"
"$stage/guard.sh" arm root "$trial" "$boot" "$trial" "$root_index" "$root_index" A 100000000 100 \
    > "$out/$trial-arm.txt" || fail root_second_arm
owner_receipt "$state/watch.ready" "$trial" && live "$receipt_pid" "$receipt_start" || fail root_second_watch
watch_pid=$receipt_pid; watch_start=$receipt_start
now=$("$stage/t2-matched-service-udp" clock) || fail root_second_clock
num "$now" || fail root_second_clock_shape
"$stage/guard.sh" launch root "$trial" "$((now + 15000000000))" \
    > "$out/$trial-launch.txt" || fail launch_wins_ack
owner_receipt "$state/child.rtt.owner" "$trial" && live "$receipt_pid" "$receipt_start" || fail root_second_rtt_identity
rtt_pid=$receipt_pid; rtt_start=$receipt_start
owner_receipt "$state/child.0.owner" "$trial" && live "$receipt_pid" "$receipt_start" || fail root_second_tx_identity
tx_pid=$receipt_pid; tx_start=$receipt_start
"$stage/guard.sh" stop root "$trial" > "$out/$trial-stop.txt" || fail root_second_stop
"$stage/guard.sh" verify root "$trial" > "$out/$trial-verify.txt" || fail root_second_verify
"$stage/guard.sh" disarm root "$trial" > "$out/$trial-disarm.txt" || fail root_second_disarm
service_absent && gone "$watch_pid" "$watch_start" &&
    gone "$rtt_pid" "$rtt_start" && gone "$tx_pid" "$tx_start" &&
    [ -f "$state/disarmed" ] && [ ! -e "$state/quarantine" ] || fail root_second_terminal
echo 'launch_then_stop=passed'

# Hold a FIFO reader open without draining. The exact mock receiver must reach
# pipe_write, then stop/disarm must terminate it and retain checked receipts.
prepare "$trial_f"
: > "$pause_initial"
: > "$block_output"
"$stage/guard.sh" arm relay "$trial" "$boot" "$trial" "$idx5" "$idx6" A 100000000 100 \
    > "$out/$trial-arm-blocked.txt" 2>&1 & arm_pid=$!
initial_paused() { [ -f "$state/initial.pause.entered" ] && [ ! -e "$state/watch.ready" ]; }
wait_for blocked_initial_pause initial_paused
mkfifo -m 0600 "$state/flow.6.csv" || fail fifo_create
sh -c 'exec 3< "$1"; exec sleep 30' _ "$state/flow.6.csv" & holder_pid=$!
holder_pair=$(pair "$holder_pid") || fail holder_identity
read -r holder_code holder_start <<EOF
$holder_pair
EOF
rm "$pause_initial"
wait "$arm_pid" || fail blocked_arm
owner_receipt "$state/watch.ready" "$trial" && live "$receipt_pid" "$receipt_start" || fail blocked_watcher
watch_pid=$receipt_pid; watch_start=$receipt_start
owner_receipt "$state/child.6.owner" "$trial" && live "$receipt_pid" "$receipt_start" || fail blocked_child
child_pid=$receipt_pid; child_start=$receipt_start
blocked_writer() {
    block_reason=ok
    block_pair=$(pair "$child_pid") || block_pair=unreadable
    block_cmdline=$(tr '\000' ' ' < "/proc/$child_pid/cmdline" 2>/dev/null) || block_cmdline=unreadable
    block_wchan=$(cat "/proc/$child_pid/wchan" 2>/dev/null) || block_wchan=unreadable
    block_syscall=$(cat "/proc/$child_pid/syscall" 2>/dev/null) || block_syscall=unreadable
    block_pair_after=$(pair "$child_pid") || block_pair_after=unreadable
    block_cmdline_after=$(tr '\000' ' ' < "/proc/$child_pid/cmdline" 2>/dev/null) || block_cmdline_after=unreadable
    block_depth=$($fifo_depth "$state/flow.6.csv" 2>/dev/null) || block_depth=unreadable
    block_fifo=no; [ ! -p "$state/flow.6.csv" ] || block_fifo=yes
    block_intent=no; [ ! -f "$state/launch.6.intent" ] || block_intent=yes
    if [ "$block_pair" = unreadable ]; then block_reason=pid_stat_unreadable; return 1; fi
    if [ "$block_pair_after" != "$block_pair" ]; then block_reason=pid_identity_changed; return 1; fi
    read -r block_code block_start <<EOF
$block_pair
EOF
    if [ "$block_start" != "$child_start" ] || [ "$block_code" = Z ] ||
       [ "$block_code" = X ]; then block_reason=pid_start_or_state; return 1; fi
    if [ "$block_fifo" != yes ]; then block_reason=fifo_identity; return 1; fi
    if [ "$block_intent" != yes ]; then block_reason=launch_intent; return 1; fi
    case "$block_cmdline" in 'yes x '|'/bin/yes x '|'/usr/bin/yes x ') :;;
        *) block_reason=cmdline_identity; return 1;; esac
    if [ "$block_cmdline_after" != "$block_cmdline" ]; then
        block_reason=cmdline_changed; return 1
    fi
    [ "$block_syscall" != unreadable ] || { block_reason=syscall_unreadable; return 1; }
    set -- $block_syscall
    # ARM64 write(64) uses a byte count; writev(66) uses an iovec count.
    [ "$#" -ge 9 ] && { [ "$1" = 64 ] || [ "$1" = 66 ]; } &&
        { [ "$2" = 0x1 ] || [ "$2" = 1 ]; } || {
            block_reason=not_stdout_write_syscall; return 1;
        }
    case "$4" in 0|'') block_reason=zero_write_count; return 1;;
        0x*)
            hex_count=${4#0x}
            case "$hex_count" in ''|*[!0-9a-fA-F]*) block_reason=write_count_shape; return 1;; esac
            case "$hex_count" in *[1-9a-fA-F]*) :;; *) block_reason=zero_write_count; return 1;; esac;;
        *) num "$4" && [ "$4" -gt 0 ] || { block_reason=write_count_shape_or_zero; return 1; };;
    esac
    case "$block_depth" in 'bytes='*' capacity='*) :;;
        *) block_reason=depth_shape_or_read; return 1;; esac
    bytes=${block_depth#bytes=}; bytes=${bytes%% *}
    capacity=${block_depth##*capacity=}
    if ! num "$bytes" || ! num "$capacity" ||
       [ "$capacity" -le 4096 ] || [ "$bytes" -lt "$(( (capacity + 1) / 2 ))" ]; then
        block_reason=depth_below_half_capacity; return 1
    fi
    return 0
}
blocked_attempt=0
until blocked_writer; do
    blocked_attempt=$((blocked_attempt + 1))
    printf 'attempt=%s reason=%s child_pid=%s expected_start=%s proc_pair=%s proc_pair_after=%s fifo=%s intent=%s cmdline=%s cmdline_after=%s wchan=%s syscall=%s depth=%s\n' \
        "$blocked_attempt" "$block_reason" "$child_pid" "$child_start" \
        "$block_pair" "$block_pair_after" "$block_fifo" "$block_intent" \
        "$block_cmdline" "$block_cmdline_after" "$block_wchan" \
        "$block_syscall" "$block_depth" >> "$out/$trial-blocked-checks.txt" || fail blocked_receipt_write
    [ "$blocked_attempt" -le 20 ] || fail "blocked_pipe_writer_$block_reason"
    sleep 1
done
printf 'attempt=%s reason=ok child_pid=%s expected_start=%s proc_pair=%s proc_pair_after=%s fifo=%s intent=%s cmdline=%s cmdline_after=%s wchan=%s syscall=%s depth=%s\n' \
    "$blocked_attempt" "$child_pid" "$child_start" "$block_pair" "$block_pair_after" "$block_fifo" \
    "$block_intent" "$block_cmdline" "$block_cmdline_after" "$block_wchan" \
    "$block_syscall" "$block_depth" \
    >> "$out/$trial-blocked-checks.txt" || fail blocked_receipt_write
depth_before=$($fifo_depth "$state/flow.6.csv") || fail blocked_depth_before
sleep 1
blocked_writer || fail blocked_writer_progress
depth_after=$($fifo_depth "$state/flow.6.csv") || fail blocked_depth_after
[ "$depth_after" = "$depth_before" ] || fail blocked_fifo_not_stable
printf 'child_pid=%s child_start=%s cmdline=%s depth=%s\n' \
    "$child_pid" "$child_start" "$block_cmdline" "$depth_after" > "$out/$trial-blocked-proof.txt"
finish_case
live "$holder_pid" "$holder_start" || fail fifo_holder_changed
kill -TERM "$holder_pid" || fail fifo_holder_stop
wait "$holder_pid" 2>/dev/null || :
gone "$holder_pid" "$holder_start" || fail fifo_holder_lingering
holder_pid=
rm "$block_output"
echo 'blocked_output_terminated=passed'

# A TERM-resistant helper must be KILLed by the exact watcher after its
# bounded grace, with the nonzero exit receipt preserved for host abstention.
prepare "$trial_i"
: > "$term_resistant"
arm
resistant_exec() {
    live "$child_pid" "$child_start" || return 1
    cmdline=$(tr '\000' ' ' < "/proc/$child_pid/cmdline") || return 1
    case "$cmdline" in 'sleep 30 '|'/bin/sleep 30 '|'/usr/bin/sleep 30 ') return 0;; esac
    return 1
}
wait_for resistant_exec resistant_exec
kill -TERM "$child_pid" || fail resistant_term_signal
sleep 1
live "$child_pid" "$child_start" || fail resistant_child_did_not_resist
finish_case
status=$(cat "$state/exit.6.status") || fail resistant_exit_receipt
num "$status" && [ "$status" -ne 0 ] || fail resistant_false_success
rm "$term_resistant"
echo 'term_resistant_child_drained=passed'

# Kill the first procd watcher before it can publish watch.initial. The
# respawned watcher must own the initial receipt and the receiver launch.
prepare "$trial_j"
: > "$pause_initial"
"$stage/guard.sh" arm relay "$trial" "$boot" "$trial" "$idx5" "$idx6" A 100000000 100 \
    > "$out/$trial-arm-pre-initial.txt" 2>&1 & arm_pid=$!
wait_for pre_initial_pause initial_paused
[ ! -e "$state/watch.initial" ] && [ ! -e "$state/watch.ready" ] || fail initial_premature
listing=$(ubus -S call service list "{\"name\":\"$service\"}") || fail initial_service_read
old_pid=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.pid") || fail initial_pid_read
num "$old_pid" || fail initial_pid_shape
old_pair=$(pair "$old_pid") || fail initial_pid_identity
read -r old_code old_start <<EOF
$old_pair
EOF
live "$old_pid" "$old_start" || fail initial_pid_not_live
kill -KILL "$old_pid" || fail initial_watcher_kill
rm "$pause_initial"
wait "$arm_pid" || fail initial_recovery_arm
owner_receipt "$state/watch.initial" "$trial" || fail initial_receipt
initial_pid=$receipt_pid; initial_start=$receipt_start
owner_receipt "$state/watch.ready" "$trial" &&
    [ "$receipt_pid" = "$initial_pid" ] &&
    [ "$receipt_start" = "$initial_start" ] &&
    [ "$receipt_pid" != "$old_pid" ] &&
    gone "$old_pid" "$old_start" &&
    live "$receipt_pid" "$receipt_start" || fail initial_respawn_identity
watch_pid=$receipt_pid; watch_start=$receipt_start
owner_receipt "$state/child.6.owner" "$trial" && live "$receipt_pid" "$receipt_start" || fail initial_child
child_pid=$receipt_pid; child_start=$receipt_start
finish_case
echo 'pre_initial_respawn=passed'

# Disconnect this caller from the real ubus socket while the procd watcher
# and receiver are live. The watcher must still stop the child through its
# state-owned request; disconnected disarm cannot claim a terminal receipt.
prepare "$trial_k"
arm
real_ubus=$(command -v ubus) || fail real_ubus_path
case "$real_ubus" in /*) :;; *) fail real_ubus_not_absolute;; esac
absent_socket=$out/nonexistent-ubus.sock
[ ! -e "$absent_socket" ] && [ ! -L "$absent_socket" ] || fail absent_socket_collision
mkdir -m 0700 "$out/fail-ubus"
cat > "$out/fail-ubus/ubus" <<'MOCK_UBUS'
#!/bin/sh
exec "$REAL_UBUS" -s "$ABSENT_SOCKET" "$@"
MOCK_UBUS
chmod 0700 "$out/fail-ubus/ubus"
disconnect_rc=0
REAL_UBUS="$real_ubus" ABSENT_SOCKET="$absent_socket" \
    PATH="$out/fail-ubus:$PATH" ubus -S call service list \
    "{\"name\":\"$service\"}" \
    > "$out/$trial-disconnected.stdout" 2> "$out/$trial-disconnected.stderr" || disconnect_rc=$?
[ "$disconnect_rc" -ne 0 ] || fail disconnected_ubus_succeeded
[ ! -e "$absent_socket" ] && [ ! -L "$absent_socket" ] || fail disconnected_socket_appeared
printf 'socket=%s rc=%s\n' "$absent_socket" "$disconnect_rc" \
    > "$out/$trial-disconnected.rc" || fail disconnected_rc_receipt
owner_receipt "$state/watch.ready" "$trial" && live "$receipt_pid" "$receipt_start" &&
    owner_receipt "$state/child.6.owner" "$trial" &&
    live "$receipt_pid" "$receipt_start" || fail disconnected_active_identity
REAL_UBUS="$real_ubus" ABSENT_SOCKET="$absent_socket" \
    PATH="$out/fail-ubus:$PATH" "$stage/guard.sh" stop relay "$trial" \
    > "$out/$trial-stop-during-disconnect.txt" || fail disconnected_stop
REAL_UBUS="$real_ubus" ABSENT_SOCKET="$absent_socket" \
    PATH="$out/fail-ubus:$PATH" "$stage/guard.sh" verify relay "$trial" \
    > "$out/$trial-verify-during-disconnect.txt" || fail disconnected_verify
if REAL_UBUS="$real_ubus" ABSENT_SOCKET="$absent_socket" \
   PATH="$out/fail-ubus:$PATH" "$stage/guard.sh" disarm relay "$trial" \
    > "$out/$trial-ubus-failed.txt" 2>&1; then
    fail ubus_failure_false_disarm
fi
[ ! -e "$state/disarmed" ] && live "$watch_pid" "$watch_start" || fail ubus_failure_false_terminal
"$stage/guard.sh" disarm relay "$trial" > "$out/$trial-disarm.txt" || fail ubus_recovery_disarm
service_absent && gone "$watch_pid" "$watch_start" &&
    gone "$child_pid" "$child_start" && [ ! -e "$state/quarantine" ] || fail ubus_recovery_terminal
echo 'active_child_ubus_disconnect_recovered=passed'

# Synthetic PID reuse: the original child has exited; a live foreign process
# is named by a receipt carrying an older starttime. The watcher must not send
# it a signal, and the exit receipt must remain nonzero for host abstention.
prepare "$trial_l"
arm
original_pid=$child_pid; original_start=$child_start
kill -KILL "$original_pid" || fail reuse_original_kill
original_exited() { gone "$original_pid" "$original_start"; }
wait_for reuse_original_exit original_exited
sleep 30 & reused_pid=$!
reused_pair=$(pair "$reused_pid") || fail reused_foreign_identity
read -r reused_code reused_start <<EOF
$reused_pair
EOF
live "$reused_pid" "$reused_start" || fail reused_foreign_not_live
printf '%s %s %s %s\n' "$boot" "$trial" "$reused_pid" "$((reused_start - 1))" \
    > "$state/child.6.owner"
"$stage/guard.sh" stop relay "$trial" > "$out/$trial-stop.txt" || fail reuse_stop
"$stage/guard.sh" verify relay "$trial" > "$out/$trial-verify.txt" || fail reuse_verify
"$stage/guard.sh" disarm relay "$trial" > "$out/$trial-disarm.txt" || fail reuse_disarm
status=$(cat "$state/exit.6.status") || fail reuse_exit_status
num "$status" && [ "$status" -ne 0 ] &&
    live "$reused_pid" "$reused_start" &&
    gone "$watch_pid" "$watch_start" && service_absent || fail reuse_signaled_foreign_or_success
kill -TERM "$reused_pid" || fail reuse_foreign_cleanup
wait "$reused_pid" 2>/dev/null || :
gone "$reused_pid" "$reused_start" || fail reuse_foreign_lingering
echo 'pid_start_stop_signal_preserved=passed'

# Test the exact PID/starttime distinction with a live foreign process. A
# receipt naming its actual start must reject verification; an older start
# describes an exited identity and must never signal the foreign process.
trial=$trial_a
stage=/tmp/wmesh-matched-service-v1-relay-$trial
state=/tmp/run/wmesh-matched-service-v1-relay-$trial
service=wmesh-matched-service-v1-relay-$trial-watch
cp "$state/child.6.owner" "$out/original-child.6.owner" || fail original_owner_copy
sleep 30 & foreign_pid=$!
foreign_pair=$(pair "$foreign_pid") || fail foreign_identity
read -r foreign_code foreign_start <<EOF
$foreign_pair
EOF
live "$foreign_pid" "$foreign_start" || fail foreign_not_live
printf '%s %s %s %s\n' "$boot" "$trial" "$foreign_pid" "$foreign_start" \
    > "$state/child.6.owner"
if "$stage/guard.sh" verify relay "$trial" > "$out/foreign-current-verify.txt" 2>&1; then
    fail foreign_current_identity_accepted
fi
live "$foreign_pid" "$foreign_start" || fail verify_signaled_foreign
printf '%s %s %s %s\n' "$boot" "$trial" "$foreign_pid" "$((foreign_start - 1))" \
    > "$state/child.6.owner"
"$stage/guard.sh" verify relay "$trial" > "$out/foreign-old-verify.txt" || fail old_identity_not_gone
live "$foreign_pid" "$foreign_start" || fail old_identity_signaled_foreign
cp "$out/original-child.6.owner" "$state/child.6.owner" || fail owner_restore
"$stage/guard.sh" verify relay "$trial" > "$out/restored-verify.txt" || fail owner_restore_verify
kill -TERM "$foreign_pid" || fail foreign_cleanup_signal
wait "$foreign_pid" 2>/dev/null || :
gone "$foreign_pid" "$foreign_start" || fail foreign_cleanup_lingering
echo 'pid_start_identity=passed'

# Extract the production proc_pair body unchanged. A mock cat emits a complete
# stat line but exits nonzero: the source helper must reject that failed read.
mkdir -m 0700 "$out/fail-proc"
printf '%s\n' 'num() { case "$1" in ""|*[!0-9]*) return 1;; esac; }' > "$out/proc-functions.sh"
awk '/^proc_pair\(\) \{/{copy=1} /^prior_idle\(\) \{/{exit} copy {print}' \
    "$guard_src" >> "$out/proc-functions.sh" || fail proc_extract
grep -q '^exact_gone() {' "$out/proc-functions.sh" || fail proc_extract_shape
cat > "$out/fail-proc/cat" <<'MOCK_CAT'
#!/bin/sh
if [ "$1" = "/proc/$BLOCK_PID/stat" ]; then
    /bin/cat "$1"
    exit 1
fi
exec /bin/cat "$@"
MOCK_CAT
chmod 0700 "$out/fail-proc/cat"
sleep 30 & blocked_pid=$!
blocked_pair=$(pair "$blocked_pid") || fail proc_test_pid
read -r blocked_code blocked_start <<EOF
$blocked_pair
EOF
BLOCK_PID=$blocked_pid PATH="$out/fail-proc:$PATH" \
    sh -c '. "$1"; if proc_pair "$2"; then exit 1; fi; exit 0' \
        _ "$out/proc-functions.sh" "$blocked_pid" \
        > "$out/unreadable-proc-result.txt" || fail proc_failed_read_accepted
if ( BLOCK_PID=$blocked_pid; PATH="$out/fail-proc:$PATH"; export BLOCK_PID PATH; dir=$out;
     archive_prior_stat X "$blocked_pid" ) > "$out/unreadable-snapshot-result.txt" 2>&1; then
    fail snapshot_failed_read_accepted
fi
if grep -qx absent "$out/X.prior.$blocked_pid.stat" 2>/dev/null; then
    fail unreadable_snapshot_recorded_absent
fi
live "$blocked_pid" "$blocked_start" || fail proc_test_process_changed
kill -TERM "$blocked_pid" || fail proc_test_cleanup
wait "$blocked_pid" 2>/dev/null || :
gone "$blocked_pid" "$blocked_start" || fail proc_test_lingering
echo 'failed_proc_read_rejected=passed'
echo 'snapshot_unreadable_proc_rejected=passed'

# Re-read every retained trial, child and watcher receipt before archiving.
# A stale service or unreadable exact process identity is an unresolved case.
terminal_case() {
    case_role=$1; trial=$2
    state=/tmp/run/wmesh-matched-service-v1-$case_role-$trial
    service=wmesh-matched-service-v1-$case_role-$trial-watch
    [ -d "$state" ] && [ ! -L "$state" ] &&
        [ "$(stat -c '%u:%a' "$state")" = 0:700 ] &&
        [ -f "$state/disarmed" ] && [ -f "$state/stopped" ] &&
        [ ! -e "$state/quarantine" ] && service_absent || return 1
    for name in watch.initial watch.ready watch.pre-stop watch.post-stop; do
        owner_receipt "$state/$name" "$trial" &&
            gone "$receipt_pid" "$receipt_start" || return 1
    done
    for intent in "$state"/launch.*.intent; do
        [ -e "$intent" ] || continue
        band=${intent##*/launch.}; band=${band%.intent}
        owner_receipt "$state/child.$band.owner" "$trial" &&
            gone "$receipt_pid" "$receipt_start" || return 1
        status=$(cat "$state/exit.$band.status") || return 1
        num "$status" || return 1
    done
}
for trial in "$trial_a" "$trial_b" "$trial_c" "$trial_d" "$trial_f" "$trial_g" "$trial_i" "$trial_j" "$trial_k" "$trial_l"; do
    terminal_case relay "$trial" || fail relay_terminal_sweep
done
for trial in "$trial_e" "$trial_h"; do
    terminal_case root "$trial" || fail root_terminal_sweep
done
tar -cf "$out/receipts.tar" -C /tmp/run \
    "wmesh-matched-service-v1-relay-$trial_a" \
    "wmesh-matched-service-v1-relay-$trial_b" \
    "wmesh-matched-service-v1-relay-$trial_c" \
    "wmesh-matched-service-v1-relay-$trial_d" \
    "wmesh-matched-service-v1-relay-$trial_f" \
    "wmesh-matched-service-v1-relay-$trial_g" \
    "wmesh-matched-service-v1-relay-$trial_i" \
    "wmesh-matched-service-v1-relay-$trial_j" \
    "wmesh-matched-service-v1-relay-$trial_k" \
    "wmesh-matched-service-v1-relay-$trial_l" \
    "wmesh-matched-service-v1-root-$trial_e" \
    "wmesh-matched-service-v1-root-$trial_h" || fail receipt_archive
echo 'all_exact_terminal_receipts=passed'
ip addr del 10.98.99.1/30 dev br-lan || fail alias6_cleanup
root_alias6=0
ip addr del 10.99.99.1/30 dev br-lan || fail alias5_cleanup
root_alias5=0
ip link del wmbhsta0 || fail veth6_cleanup
created6=0
ip link del wmbhsta1 || fail veth5_cleanup
created5=0
after_addr=$(ip -4 -o addr show dev br-lan) || fail final_address_read
after_route=$(ip -4 route get 192.168.1.2 from 192.168.1.1) || fail final_route_read
[ ! -e /sys/class/net/wmbhsta0 ] && [ ! -e /sys/class/net/wmbhsta1 ] &&
    [ "$after_addr" = "$baseline_addr" ] &&
    [ "$after_route" = "$baseline_route" ] ||
    fail vm_network_cleanup
echo 'vm_network_restored=passed'
printf 'verified\n' > "$out/all-terminal.flag" || fail final_flag_write
chmod 0600 "$out/all-terminal.flag" || fail final_flag_mode
flag_mode=$(stat -c '%u:%a' "$out/all-terminal.flag") || fail final_flag_read
[ "$flag_mode" = 0:600 ] || fail final_flag_identity
echo 'fixture=passed'
exit 0

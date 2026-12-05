#!/bin/sh
# SOURCE ONLY. Disposable OpenWrt QEMU fault fixture; never run on T2.
set -eu
fail() { echo "dualflow_vm_error=$1" >&2; exit 1; }
helper=$1
guard_src=$2
init_src=$3
root_init_src=$4
out=$5
sentinel=/tmp/wmesh-disposable-vm-authorized
stage=/tmp/wmesh-dualflow-relay-stage
state=/tmp/run/wmesh-dualflow-relay
service=wmesh-dualflow-relay-watch
pause=/tmp/wmesh-dualflow-vm-pause-before-receipt
boot=$(cat /proc/sys/kernel/random/boot_id)
nonce1=0123456789abcdeffedcba9876543210
nonce2=1123456789abcdeffedcba9876543210
nonce3=2123456789abcdeffedcba9876543210
nonce4=3123456789abcdeffedcba9876543210
initial_pause=/tmp/wmesh-dualflow-vm-pause-before-initial
launch_pause=/tmp/wmesh-dualflow-vm-pause-before-launch-final
root_stage=/tmp/wmesh-dualflow-root-stage
root_state=/tmp/run/wmesh-dualflow-root
root_service=wmesh-dualflow-root-watch

[ "$(id -u)" = 0 ] && grep -qi openwrt /etc/os-release &&
[ -f "$sentinel" ] && [ ! -L "$sentinel" ] &&
[ "$(stat -c '%u:%a' "$sentinel")" = 0:600 ] &&
[ "$(cat "$sentinel")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] &&
[ ! -e /sys/class/net/wmbhsta0 ] && [ ! -e /sys/class/net/wmbhsta1 ] &&
[ -d /sys/class/net/br-lan/bridge ] &&
[ ! -e /sys/class/net/br-lan/master ] &&
[ ! -e "$root_stage" ] &&
[ ! -e "$root_state" ] &&
[ ! -e "$stage" ] && [ ! -e "$state" ] &&
{ cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null |
  tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; } &&
ls /sys/bus/virtio/devices/virtio* >/dev/null 2>&1 &&
[ -x "$helper" ] && [ -f "$guard_src" ] && [ -f "$init_src" ] &&
[ -f "$root_init_src" ] || {
    echo disposable_qemu_preflight_failed >&2; exit 2;
}
baseline_br_addr=$(ip -4 -o addr show dev br-lan) || {
    echo disposable_bridge_read_failed >&2; exit 2;
}
baseline_br_path=$(readlink -f /sys/class/net/br-lan) || exit 2
baseline_eth0_master=$(readlink -f /sys/class/net/eth0/master) || exit 2
[ "$baseline_eth0_master" = "$baseline_br_path" ] || {
    echo disposable_eth0_bridge_identity_failed >&2; exit 2;
}
baseline_br_idx=$(cat /sys/class/net/br-lan/ifindex) || exit 2
baseline_eth0_idx=$(cat /sys/class/net/eth0/ifindex) || exit 2
case "$baseline_br_addr" in *' inet 192.168.1.1/24 '*) :;;
    *) echo disposable_management_address_missing >&2; exit 2;; esac
baseline_mgmt_route=$(ip -4 route get 192.168.1.2 from 192.168.1.1) || exit 2
case "$baseline_mgmt_route" in *' dev br-lan '*) :;;
    *) echo disposable_management_route_changed >&2; exit 2;; esac
if printf '%s\n' "$baseline_br_addr" |
   grep -Eq ' inet 10\.98\.99\.1/| inet 10\.99\.99\.1/'; then
    echo disposable_bridge_alias_collision >&2; exit 2
fi

num() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
pair() {
    [ -r "/proc/$1/stat" ] || return 1
    line=$(cat "/proc/$1/stat") || return 1
    tail=${line##*) }
    [ "$tail" != "$line" ] || return 1
    set -- $tail
    [ "$#" -ge 20 ] || return 1
    code=$1; shift 19
    num "$1" && printf '%s %s\n' "$code" "$1"
}
gone() {
    [ -e "/proc/$1" ] || return 0
    result=$(pair "$1") || return 1
    read -r code start <<EOF
$result
EOF
    [ "$start" != "$2" ] || [ "$code" = Z ] || [ "$code" = X ]
}
wait_for() {
    name=$1; shift
    n=0
    until "$@"; do
        n=$((n+1)); [ "$n" -le 12 ] || { echo "$name=timeout" >&2; exit 1; }
        sleep 1
    done
}
ready() { [ -f "$state/watch.ready" ]; }
initial_paused() {
    [ -f "$state/initial.pause.entered" ] && [ ! -e "$state/watch.initial" ] &&
        [ ! -e "$state/watch.ready" ];
}
intent_without_owner() {
    [ -f "$state/launch.5.intent" ] && [ -f "$state/launch.6.intent" ] &&
    [ -f "$state/pause.5.entered" ] && [ -f "$state/pause.6.entered" ] &&
    [ ! -e "$state/child.5.owner" ] && [ ! -e "$state/child.6.owner" ];
}
new_watcher() {
    read -r wb wn wp ws < "$state/watch.ready" || return 1
    [ "$wb" = "$boot" ] && [ "$wp" != "$old_pid" ] && num "$wp" &&
        num "$ws" && gone "$old_pid" "$old_start"
}
terminal() {
    [ -f "$state/stopped" ] && [ ! -e "$state/active" ] &&
        [ ! -e "$state/quarantine" ];
}
root_launch_paused() { [ -f "$root_state/launch.final.pause.entered" ]; }
root_stop_requested() { [ -f "$root_state/stop.request" ]; }
cleanup() {
    [ ! -e "$initial_pause" ] || rm "$initial_pause"
    [ ! -e "$launch_pause" ] || rm "$launch_pause"
    [ ! -e "$pause" ] || rm "$pause"
    [ "${alias6_added:-no}" != yes ] || ip addr del 10.98.99.1/30 dev br-lan 2>/dev/null || :
    [ "${alias5_added:-no}" != yes ] || ip addr del 10.99.99.1/30 dev br-lan 2>/dev/null || :
    [ ! -e /sys/class/net/wmbhsta0 ] || ip link del wmbhsta0 2>/dev/null || :
    [ ! -e /sys/class/net/wmbhsta1 ] || ip link del wmbhsta1 2>/dev/null || :
}
trap cleanup EXIT INT TERM
mkdir -m 0700 "$out" "$stage"
printf 'br_path=%s\nbr_ifindex=%s\neth0_ifindex=%s\neth0_master=%s\naddresses=%s\nroute=%s\n' \
    "$baseline_br_path" "$baseline_br_idx" "$baseline_eth0_idx" \
    "$baseline_eth0_master" "$baseline_br_addr" "$baseline_mgmt_route" \
    > "$out/bridge-before.txt"
cp "$helper" "$stage/t2-dualflow-udp"
hash=$(sha256sum "$stage/t2-dualflow-udp"); hash=${hash%% *}
grep -qx "expected_sha=$hash" "$guard_src" || fail production_guard_pin
cp "$guard_src" "$stage/guard.sh"
cp "$init_src" "$stage/$service"
chmod 755 "$stage/t2-dualflow-udp" "$stage/guard.sh" "$stage/$service"
ip link add wmbhsta0 type veth peer name dual6p
ip link add wmbhsta1 type veth peer name dual5p
ip addr add 10.98.99.2/30 dev wmbhsta0
ip addr add 10.99.99.2/30 dev wmbhsta1
ip link set wmbhsta0 up
ip link set wmbhsta1 up
idx5=$(cat /sys/class/net/wmbhsta1/ifindex)
idx6=$(cat /sys/class/net/wmbhsta0/ifindex)
guard=$stage/guard.sh

# Kill the first procd watcher before it can publish watch.initial. The
# respawned watcher must own the first durable initial receipt before launch.
: > "$initial_pause"
"$guard" arm relay "$boot" "$nonce1" "$idx5" "$idx6" > "$out/arm-before-initial.txt" 2>&1 & arm_pid=$!
wait_for initial_paused initial_paused
listing=$(ubus -S call service list "{\"name\":\"$service\"}")
old_pid=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.pid")
num "$old_pid"
result=$(pair "$old_pid")
read -r code old_start <<EOF
$result
EOF
kill -KILL "$old_pid"
rm "$initial_pause"
wait_for ready ready
read -r ib in ip is < "$state/watch.initial"
read -r wb wn wp ws < "$state/watch.ready"
[ "$ib" = "$boot" ] && [ "$in" = "$nonce1" ] &&
    [ "$ip" = "$wp" ] && [ "$is" = "$ws" ] &&
    [ "$wp" != "$old_pid" ] && gone "$old_pid" "$old_start"
"$guard" stop relay > "$out/before-initial-stop.txt"
"$guard" verify relay > "$out/before-initial-verify.txt"
"$guard" disarm relay > "$out/before-initial-disarm.txt"
cp "$state/watch.initial" "$out/before-initial-watch.initial"
cp "$state/watch.post-stop" "$out/before-initial-watch.post-stop"
wait "$arm_pid" 2>/dev/null || :
echo dualflow_before_initial_watcher_recovery=passed
mv "$state" "$out/before-initial-state"

# Kill the watcher while child 5 is held before its receipt. No terminal
# success may be published until the late child records identity and exits.
: > "$pause"
"$guard" arm relay "$boot" "$nonce2" "$idx5" "$idx6" > "$out/arm-pre-receipt.txt" 2>&1 & arm_pid=$!
wait_for intent_without_owner intent_without_owner
read -r wb wn old_pid old_start < "$state/watch.ready"
kill -KILL "$old_pid"
wait_for new_watcher new_watcher
[ -f "$state/quarantine" ] && [ -f "$state/stop.request" ]
if "$guard" verify relay > "$out/pre-receipt-verify.txt" 2>&1; then
    echo missing_receipt_false_terminal >&2; exit 1
fi
cp "$state/watch.ready" "$out/pre-receipt-watch.respawned"
rm "$pause"
wait_for terminal terminal
"$guard" stop relay > "$out/pre-receipt-stop.txt"
"$guard" verify relay > "$out/pre-receipt-terminal.txt"
"$guard" disarm relay > "$out/pre-receipt-disarm.txt"
read -r wb wn wp ws < "$state/watch.ready"
gone "$old_pid" "$old_start" && gone "$wp" "$ws"
ubus -S call service list "{\"name\":\"$service\"}" > "$out/pre-receipt-service.txt"
grep -qx '{}' "$out/pre-receipt-service.txt"
cp "$state/watch.initial" "$out/pre-receipt-watch.initial"
cp "$state/child.5.owner" "$out/pre-receipt-child.5.owner"
cp "$state/child.6.owner" "$out/pre-receipt-child.6.owner"
wait "$arm_pid" 2>/dev/null || :
echo dualflow_missing_receipt_quarantine=passed

# A live but stopped watcher cannot promise deadline cleanup. A bounded
# external controller must notice stop failure, resume/recover, then verify.
mv "$state" "$out/first-state"
"$guard" arm relay "$boot" "$nonce3" "$idx5" "$idx6" > "$out/arm-stopped-watch.txt"
[ -f "$state/child.5.owner" ] && [ -f "$state/child.6.owner" ] &&
grep -q '^# ready=1 role=rx flow=5 ' "$state/flow.5.csv" &&
grep -q '^# ready=1 role=rx flow=6 ' "$state/flow.6.csv"
echo dualflow_normal_dual_receiver_ready=passed
read -r wb wn old_pid old_start < "$state/watch.ready"
kill -STOP "$old_pid"
if "$guard" stop relay > "$out/stopped-watch-stop.txt" 2>&1; then
    echo stopped_watcher_false_terminal >&2; exit 1
fi
! grep -q 'dualflow=stopped' "$out/stopped-watch-stop.txt"
kill -CONT "$old_pid"
wait_for terminal terminal
"$guard" stop relay > "$out/resumed-watch-stop.txt"
"$guard" verify relay > "$out/resumed-watch-verify.txt"
"$guard" disarm relay > "$out/resumed-watch-disarm.txt"
read -r wb wn wp ws < "$state/watch.ready"
gone "$old_pid" "$old_start" && gone "$wp" "$ws"
ubus -S call service list "{\"name\":\"$service\"}" > "$out/resumed-watch-service.txt"
grep -qx '{}' "$out/resumed-watch-service.txt"
cp "$state/watch.initial" "$out/resumed-watch.initial"
cp "$state/watch.pre-stop" "$out/resumed-watch.pre-stop"
cp "$state/watch.post-stop" "$out/resumed-watch.post-stop"
echo dualflow_stopped_watcher_external_recovery=passed

# Root sender target is committed, both children become ready, then a stop
# wins before the final launched acknowledgement. No TX row may be emitted.
mkdir -m 0700 "$root_stage"
cp "$helper" "$root_stage/t2-dualflow-udp"
grep -qx "expected_sha=$hash" "$guard_src" || fail production_guard_pin
cp "$guard_src" "$root_stage/guard.sh"
cp "$root_init_src" "$root_stage/$root_service"
chmod 755 "$root_stage/t2-dualflow-udp" "$root_stage/guard.sh" \
    "$root_stage/$root_service"
ip addr add 10.98.99.1/30 dev br-lan
alias6_added=yes
ip addr add 10.99.99.1/30 dev br-lan
alias5_added=yes
root_idx=$(cat /sys/class/net/br-lan/ifindex)
root_guard=$root_stage/guard.sh
"$root_guard" arm root "$boot" "$nonce4" "$root_idx" "$root_idx" > "$out/root-arm.txt"
target_now=$("$root_stage/t2-dualflow-udp" clock)
num "$target_now"
target=$((target_now + 8000000000))
: > "$launch_pause"
"$root_guard" launch root "$target" > "$out/root-launch-raced.txt" 2>&1 & launch_pid=$!
wait_for root_launch_paused root_launch_paused
"$root_guard" stop root > "$out/root-stop-raced.txt" 2>&1 & root_stop_pid=$!
wait_for root_stop_requested root_stop_requested
rm "$launch_pause"
if wait "$launch_pid"; then echo launch_after_stop_false_success >&2; exit 1; fi
wait "$root_stop_pid"
"$root_guard" verify root > "$out/root-verify.txt"
"$root_guard" disarm root > "$out/root-disarm.txt"
! grep -q '^tx,' "$root_state/flow.5.csv"
! grep -q '^tx,' "$root_state/flow.6.csv"
cp "$root_state/watch.initial" "$out/root-watch.initial"
cp "$root_state/watch.pre-stop" "$out/root-watch.pre-stop"
cp "$root_state/watch.post-stop" "$out/root-watch.post-stop"
echo dualflow_root_launch_stop_serialized=passed

# Exact cleanup is a result gate; EXIT trap is only a fallback on failure.
[ "${alias6_added:-no}" = yes ] &&
    ip addr del 10.98.99.1/30 dev br-lan || {
        echo trial_alias6_removal_failed >&2; exit 1;
    }
alias6_added=no
[ "${alias5_added:-no}" = yes ] &&
    ip addr del 10.99.99.1/30 dev br-lan || {
        echo trial_alias5_removal_failed >&2; exit 1;
    }
alias5_added=no
after_br_addr=$(ip -4 -o addr show dev br-lan) || exit 1
if printf '%s\n' "$after_br_addr" |
   grep -Eq ' inet 10\.98\.99\.1/| inet 10\.99\.99\.1/'; then
    echo trial_alias_remains >&2; exit 1
fi
after_br_path=$(readlink -f /sys/class/net/br-lan) || exit 1
after_eth0_master=$(readlink -f /sys/class/net/eth0/master) || exit 1
after_br_idx=$(cat /sys/class/net/br-lan/ifindex) || exit 1
after_eth0_idx=$(cat /sys/class/net/eth0/ifindex) || exit 1
after_mgmt_route=$(ip -4 route get 192.168.1.2 from 192.168.1.1) || exit 1
printf 'br_path=%s\nbr_ifindex=%s\neth0_ifindex=%s\neth0_master=%s\naddresses=%s\nroute=%s\n' \
    "$after_br_path" "$after_br_idx" "$after_eth0_idx" \
    "$after_eth0_master" "$after_br_addr" "$after_mgmt_route" \
    > "$out/bridge-after.txt"
cmp -s "$out/bridge-before.txt" "$out/bridge-after.txt" || {
    echo stock_bridge_not_restored >&2; exit 1;
}
echo dualflow_stock_bridge_restored=passed
echo fixture=passed

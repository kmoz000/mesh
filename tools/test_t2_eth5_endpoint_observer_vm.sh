#!/bin/sh
# Disposable ARM/OpenWrt QEMU only. Never run on a T2.
# Usage: test_t2_eth5_endpoint_observer_vm.sh OBSERVER UDP_PEER OUTPUT_DIR
set -eu
observer=${1:?observer binary}
udp_peer=${2:?UDP peer binary}
stage=${3:?new output directory}
sentinel=/tmp/wmesh-disposable-vm-authorized
ns=t2eobs$$

[ "$(id -u)" = 0 ] && grep -qi openwrt /etc/os-release &&
[ -f "$sentinel" ] && [ ! -L "$sentinel" ] &&
[ "$(stat -c '%u:%a' "$sentinel")" = 0:600 ] &&
[ "$(cat "$sentinel")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] &&
[ ! -e /sys/class/net/eth5 ] && [ ! -e /sys/class/net/wmbhsta0 ] &&
{ cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null |
  tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; } &&
ls /sys/bus/virtio/devices/virtio* >/dev/null 2>&1 &&
[ -x "$observer" ] && [ -x "$udp_peer" ] &&
command -v ip >/dev/null 2>&1 &&
[ ! -e "$stage" ] && [ ! -e "/var/run/netns/$ns" ] || {
    echo disposable_qemu_preflight_failed >&2; exit 2;
}

observer_pid=
server_pid=
watch_pid=
cleanup() {
    [ -z "$watch_pid" ] || kill "$watch_pid" 2>/dev/null || :
    [ -z "$observer_pid" ] || kill "$observer_pid" 2>/dev/null || :
    [ -z "$server_pid" ] || kill "$server_pid" 2>/dev/null || :
    ip netns del "$ns" 2>/dev/null || :
    ip link del eth5 2>/dev/null || :
}
trap cleanup EXIT INT TERM
mkdir -m 0700 "$stage"
ip netns add "$ns"
ip link add eth5 type veth peer name t2eth5p
ip link set t2eth5p netns "$ns"
ip addr add 198.19.51.245/24 dev eth5
ip link set eth5 up
ip -n "$ns" addr add 198.19.51.171/24 dev t2eth5p
ip -n "$ns" link set lo up
ip -n "$ns" link set t2eth5p up
boot_id=$(cat /proc/sys/kernel/random/boot_id)
ifindex=$(cat /sys/class/net/eth5/ifindex)
ip netns exec "$ns" "$udp_peer" server >"$stage/server.out" 2>"$stage/server.err" &
server_pid=$!
sleep 1
"$observer" "$boot_id" "$ifindex" 198.19.51.245 198.19.51.171 51820 >"$stage/capture.csv" 2>"$stage/capture.err" &
observer_pid=$!
( sleep 25; kill "$observer_pid" 2>/dev/null || : ) &
watch_pid=$!
ready=0
for _ in 1 2 3 4 5; do
    if grep -q '^# ready=1 ' "$stage/capture.csv"; then ready=1; break; fi
    kill -0 "$observer_pid" 2>/dev/null || break
    sleep 1
done
[ "$ready" = 1 ] || { echo observer_not_ready >&2; exit 1; }
"$udp_peer" client >"$stage/client.out" 2>"$stage/client.err"
wait "$server_pid"
server_pid=
wait "$observer_pid"
observer_pid=
kill "$watch_pid" 2>/dev/null || :
watch_pid=
grep -q '^capture_summary reason=deadline ' "$stage/capture.err"
grep -q ',egress,' "$stage/capture.csv"
grep -q ',ingress,' "$stage/capture.csv"
grep -q 'matched=2 egress=1 ingress=1 local_port=39001 exit=0' "$stage/capture.err"
test "$(grep -c ',540$' "$stage/capture.csv")" = 2
! grep -q 'WMO1' "$stage/capture.csv"
elapsed_ms=$(sed -n 's/.* elapsed_ms=\([0-9][0-9]*\) .*/\1/p' "$stage/capture.err")
cpu_user_us=$(sed -n 's/.* cpu_user_us=\([0-9][0-9]*\) .*/\1/p' "$stage/capture.err")
cpu_sys_us=$(sed -n 's/.* cpu_sys_us=\([0-9][0-9]*\)$/\1/p' "$stage/capture.err")
[ -n "$elapsed_ms" ] && [ "$elapsed_ms" -ge 20000 ] && [ "$elapsed_ms" -le 23000 ]
[ -n "$cpu_user_us" ] && [ -n "$cpu_sys_us" ] &&
[ "$((cpu_user_us + cpu_sys_us))" -le 2000000 ]
printf '%s\n' fixture_passed

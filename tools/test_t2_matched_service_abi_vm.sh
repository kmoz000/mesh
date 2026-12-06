#!/bin/sh
# Disposable QEMU/OpenWrt only. Socket ABI checks; no load packets.
set -eu
udp=$1 icmp=$2 fixture_helper=$3 stage=$4
sentinel=/tmp/wmesh-disposable-vm-authorized
ns=abi$$
if [ "$(id -u)" != 0 ] || ! grep -qi openwrt /etc/os-release ||
   [ ! -f "$sentinel" ] || [ -L "$sentinel" ] ||
   [ "$(stat -c '%u:%a' "$sentinel")" != 0:600 ] ||
   [ "$(cat "$sentinel")" != I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] ||
   [ -e /sys/class/net/wmbhsta0 ] || [ -e /sys/class/net/wmbhsta1 ] ||
   [ -e /sys/class/net/eth5 ] || [ -e /sys/class/net/t2br ] ||
   ! { cat /proc/device-tree/model /proc/device-tree/compatible 2>/dev/null |
       tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; } ||
   ! ls /sys/bus/virtio/devices/virtio* >/dev/null 2>&1 ||
   [ -e "$stage" ] || [ ! -x "$udp" ] || [ ! -x "$icmp" ] ||
   [ ! -x "$fixture_helper" ] || ! command -v strace >/dev/null ||
   ! command -v tcpdump >/dev/null; then
    echo abi_vm_preflight_failed >&2; exit 2
fi
ip -o link show > /tmp/abi-network-before.$$
ip -4 route show table all > /tmp/abi-routes-before.$$
mkdir -m 0700 "$stage"
cp /tmp/abi-network-before.$$ "$stage/network.before"
cp /tmp/abi-routes-before.$$ "$stage/routes.before"
capture6= capture5= holder= cleaned=no
cleanup() {
    for p in "$holder" "$capture6" "$capture5"; do
        [ -z "$p" ] || { kill "$p" 2>/dev/null || :; wait "$p" 2>/dev/null || :; }
    done
    ip netns del "$ns" 2>/dev/null || :
    ip link del t2br 2>/dev/null || :
    ip link del t26p 2>/dev/null || :
    ip link del t25p 2>/dev/null || :
}
trap 'rc=$?; trap - EXIT; [ "$cleaned" = yes ] || cleanup; exit "$rc"' EXIT
ip netns add "$ns"
ip link add t2br type bridge
ip link add t26p type veth peer name t26r
ip link add t25p type veth peer name t25r
ip link set t26r netns "$ns"
ip link set t25r netns "$ns"
ip link set t26p master t2br
ip link set t25p master t2br
ip addr add 198.18.6.1/30 dev t2br
ip addr add 198.18.5.1/30 dev t2br
ip link set t2br up
ip link set t26p up
ip link set t25p up
ip -n "$ns" addr add 198.18.6.2/30 dev t26r
ip -n "$ns" addr add 198.18.5.2/30 dev t25r
ip -n "$ns" link set lo up
ip -n "$ns" link set t26r up
ip -n "$ns" link set t25r up
brindex=$(cat /sys/class/net/t2br/ifindex)
idx6=$(ip netns exec "$ns" cat /sys/class/net/t26r/ifindex)
idx5=$(ip netns exec "$ns" cat /sys/class/net/t25r/ifindex)
case "$brindex:$idx6:$idx5" in *[!0-9:]*|:*|*::*) exit 2;; esac
ip netns exec "$ns" tcpdump -ni t26r -U -w "$stage/observe6.pcap" \
    'udp port 5201 or icmp' > "$stage/observe6.out" 2> "$stage/observe6.err" & capture6=$!
ip netns exec "$ns" tcpdump -ni t25r -U -w "$stage/observe5.pcap" \
    'udp port 5201 or icmp' > "$stage/observe5.out" 2> "$stage/observe5.err" & capture5=$!
sleep 1
kill -0 "$capture6" && kill -0 "$capture5"
grep -q 'listening on t26r' "$stage/observe6.err"
grep -q 'listening on t25r' "$stage/observe5.err"
[ "$(stat -c '%s' "$stage/observe6.pcap")" -ge 24 ]
[ "$(stat -c '%s' "$stage/observe5.pcap")" -ge 24 ]
tcpdump -nn -r "$stage/observe6.pcap" > "$stage/observe6.pre" 2> "$stage/observe6.pre.err"
tcpdump -nn -r "$stage/observe5.pcap" > "$stage/observe5.pre" 2> "$stage/observe5.pre.err"
[ ! -s "$stage/observe6.pre" ] && [ ! -s "$stage/observe5.pre" ]
echo abi_observers_armed=passed
run_good() {
    name=$1; shift
    strace -o "$stage/$name.trace" \
        -e trace=sendto,sendmsg,sendmmsg,recvfrom,recvmsg,recvmmsg \
        "$@" > "$stage/$name.stdout" 2> "$stage/$name.stderr"
    [ "$(wc -l < "$stage/$name.stdout")" -eq 1 ]
    grep -Eq '^abi_ok=1 .* sent=0 received=0$' "$stage/$name.stdout"
    ! grep -Eq '^(sendto|sendmsg|sendmmsg|recvfrom|recvmsg|recvmmsg)\(' "$stage/$name.trace"
    grep -q 'exited with 0' "$stage/$name.trace"
}
run_bad() {
    name=$1; shift
    set +e
    strace -o "$stage/$name.trace" \
        -e trace=sendto,sendmsg,sendmmsg,recvfrom,recvmsg,recvmmsg \
        "$@" > "$stage/$name.stdout" 2> "$stage/$name.stderr"
    rc=$?
    set -e
    [ "$rc" -eq 2 ]
    ! grep -q 'abi_ok=1' "$stage/$name.stdout"
    ! grep -Eq '^(sendto|sendmsg|sendmmsg|recvfrom|recvmsg|recvmmsg)\(' "$stage/$name.trace"
    grep -q 'exited with 2' "$stage/$name.trace"
}
for arm in A B C; do
    run_good "udp-tx-$arm" "$udp" abi tx "$arm" "$brindex"
    run_good "icmp-$arm" "$icmp" abi "$arm" "$brindex"
done
run_good udp-rx-A ip netns exec "$ns" "$udp" abi rx A 6 "$idx6"
run_good udp-rx-B ip netns exec "$ns" "$udp" abi rx B 5 "$idx5"
run_good udp-rx-C6 ip netns exec "$ns" "$udp" abi rx C 6 "$idx6"
run_good udp-rx-C5 ip netns exec "$ns" "$udp" abi rx C 5 "$idx5"
echo abi_positive_zero_syscalls=passed
run_bad wrong-root-ifindex "$udp" abi tx A "$((brindex + 1))"
run_bad wrong-relay-ifindex ip netns exec "$ns" "$udp" abi rx A 6 "$idx5"
run_bad wrong-arm-path ip netns exec "$ns" "$udp" abi rx A 5 "$idx5"
echo abi_wrong_identity_refused=passed
ip addr del 198.18.6.1/30 dev t2br
run_bad missing-root-address "$udp" abi tx A "$brindex"
run_bad missing-icmp-address "$icmp" abi A "$brindex"
ip addr add 198.18.6.1/30 dev t2br
echo abi_missing_address_refused=passed
"$fixture_helper" hold t2br 198.18.6.1 52160 > "$stage/holder.out" 2> "$stage/holder.err" & holder=$!
sleep 1
grep -qx hold_ready=1 "$stage/holder.out"
run_bad occupied-root-port "$udp" abi tx A "$brindex"
kill "$holder"; wait "$holder" 2>/dev/null || :; holder=
"$fixture_helper" hold t2br 198.18.5.1 52161 > "$stage/holder-second.out" 2> "$stage/holder-second.err" & holder=$!
sleep 1
grep -qx hold_ready=1 "$stage/holder-second.out"
run_bad occupied-second-C-port "$udp" abi tx C "$brindex"
run_good udp-first-port-released "$udp" abi tx A "$brindex"
kill "$holder"; wait "$holder" 2>/dev/null || :; holder=
echo abi_occupied_port_refused=passed
set +e
strace -o "$stage/raw-cap-denied.trace" \
    -e trace=execve,setgid,setuid,socket,sendto,sendmsg,sendmmsg,recvfrom,recvmsg,recvmmsg \
    "$fixture_helper" drop "$icmp" abi A "$brindex" \
    > "$stage/raw-cap-denied.stdout" 2> "$stage/raw-cap-denied.stderr"
raw_rc=$?
set -e
[ "$raw_rc" -eq 2 ]
grep -Eq 'setgid\(65534\) += +0' "$stage/raw-cap-denied.trace"
grep -Eq 'setuid\(65534\) += +0' "$stage/raw-cap-denied.trace"
grep -Fq "execve(\"$icmp\"" "$stage/raw-cap-denied.trace"
grep -Eq 'socket\(AF_INET, .*SOCK_RAW.*IPPROTO_ICMP\) += +-1 (EPERM|EACCES)' "$stage/raw-cap-denied.trace"
! grep -q 'abi_ok=1' "$stage/raw-cap-denied.stdout"
! grep -Eq '^(sendto|sendmsg|sendmmsg|recvfrom|recvmsg|recvmmsg)\(' "$stage/raw-cap-denied.trace"
echo abi_raw_privilege_refused=passed
kill "$capture6" "$capture5"
wait "$capture6" 2>/dev/null || :; wait "$capture5" 2>/dev/null || :
capture6= capture5=
tcpdump -nn -r "$stage/observe6.pcap" > "$stage/observe6.packets" 2> "$stage/observe6.read.err"
tcpdump -nn -r "$stage/observe5.pcap" > "$stage/observe5.packets" 2> "$stage/observe5.read.err"
[ ! -s "$stage/observe6.packets" ] && [ ! -s "$stage/observe5.packets" ]
echo abi_observer_zero_packets=passed
cleanup
cleaned=yes
ip -o link show > "$stage/network.after"
ip -4 route show table all > "$stage/routes.after"
cmp "$stage/network.before" "$stage/network.after"
cmp "$stage/routes.before" "$stage/routes.after"
[ ! -e "/var/run/netns/$ns" ] && [ ! -e /sys/class/net/t2br ]
echo abi_terminal_network_equal=passed
echo fixture=passed

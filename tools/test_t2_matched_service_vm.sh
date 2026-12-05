#!/bin/sh
# Disposable OpenWrt/QEMU only; never invoke on T2 hardware.
set -eu
helper=$1 injector=$2 unit=$3 stage=$4
sentinel=/tmp/wmesh-disposable-vm-authorized
ns=t2abc$$
nonce=0123456789abcdeffedcba9876543210
badnonce=1123456789abcdeffedcba9876543210
if [ "$(id -u)" != 0 ] || ! grep -qi openwrt /etc/os-release ||
   [ ! -f "$sentinel" ] || [ -L "$sentinel" ] ||
   [ "$(stat -c '%u:%a' "$sentinel")" != 0:600 ] ||
   [ "$(cat "$sentinel")" != I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] ||
   [ -e /sys/class/net/wmbhsta0 ] || [ -e /sys/class/net/wmbhsta1 ] ||
   [ -e /sys/class/net/eth5 ] || [ -e /sys/class/net/t2br ] ||
   ! { cat /proc/device-tree/model /proc/device-tree/compatible \
       /sys/class/dmi/id/product_name 2>/dev/null | tr '\000' '\n' |
       grep -Eiq 'qemu|linux,dummy-virt'; } ||
   ! ls /sys/bus/virtio/devices/virtio* >/dev/null 2>&1 ||
   [ -e "$stage" ] || [ -e "/var/run/netns/$ns" ] ||
   [ ! -x "$helper" ] || [ ! -x "$injector" ] || [ ! -x "$unit" ]; then
    echo disposable_qemu_preflight_failed >&2; exit 2
fi
rx6= rx5= tx= watcher=
cleanup() {
    for pid in "$watcher" "$tx" "$rx6" "$rx5"; do
        [ -z "$pid" ] || kill "$pid" 2>/dev/null || :
    done
    ip netns del "$ns" 2>/dev/null || :
    ip link del t2br 2>/dev/null || :
    ip link del t26p 2>/dev/null || :
    ip link del t25p 2>/dev/null || :
}
trap cleanup EXIT INT TERM
mkdir -m 0700 "$stage"
"$unit" > "$stage/unit.txt"
grep -qx 'matched_udp_pure_vectors=passed' "$stage/unit.txt"
echo pure_scheduler_parser=passed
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
ip netns exec "$ns" sh -c 'echo 1 > /proc/sys/net/ipv4/conf/all/arp_ignore'
brindex=$(cat /sys/class/net/t2br/ifindex)
idx6=$(ip netns exec "$ns" cat /sys/class/net/t26r/ifindex)
idx5=$(ip netns exec "$ns" cat /sys/class/net/t25r/ifindex)
case "$brindex:$idx6:$idx5" in *[!0-9:]*|:*|*::*) exit 2;; esac
ip route get 198.18.6.2 from 198.18.6.1 > "$stage/route6.txt"
ip route get 198.18.5.2 from 198.18.5.1 > "$stage/route5.txt"
grep -q 'dev t2br' "$stage/route6.txt"
grep -q 'dev t2br' "$stage/route5.txt"
if ip netns exec "$ns" "$helper" rx C 6 "$nonce" "$idx5" 100 \
     > "$stage/wrong-ifindex.out" 2> "$stage/wrong-ifindex.err"; then exit 1; fi
! grep -q 'ready=1' "$stage/wrong-ifindex.out"
echo wrong_ifindex_refused=passed

target_ns() {
    awk '{printf "%.0f\n", ($1 + 2.5) * 1000000000}' /proc/uptime
}
start_rx() {
    arm=$1
    if [ "$arm" != B ]; then
        ip netns exec "$ns" "$helper" rx "$arm" 6 "$nonce" "$idx6" 100 \
            > "$stage/$arm-rx6.csv" 2> "$stage/$arm-rx6.err" & rx6=$!
    fi
    if [ "$arm" != A ]; then
        ip netns exec "$ns" "$helper" rx "$arm" 5 "$nonce" "$idx5" 100 \
            > "$stage/$arm-rx5.csv" 2> "$stage/$arm-rx5.err" & rx5=$!
    fi
    sleep 1
    [ -z "$rx6" ] || grep -q "# ready=1 role=rx arm=$arm path=6 epochs=100 ifindex=$idx6" "$stage/$arm-rx6.csv"
    [ -z "$rx5" ] || grep -q "# ready=1 role=rx arm=$arm path=5 epochs=100 ifindex=$idx5" "$stage/$arm-rx5.csv"
}
finish_rx() {
    arm=$1
    set +e
    wait "$tx"; txrc=$?; tx=
    r6rc=0; r5rc=0
    if [ -n "$rx6" ]; then wait "$rx6"; r6rc=$?; rx6=; fi
    if [ -n "$rx5" ]; then wait "$rx5"; r5rc=$?; rx5=; fi
    set -e
    printf '%s %s %s\n' "$txrc" "$r6rc" "$r5rc" > "$stage/$arm-status.txt"
    [ "$txrc" = 0 ] && [ "$r6rc" = 0 ] && [ "$r5rc" = 0 ]
    tx6=$(grep -c "^tx,$arm,[0-9]*,6," "$stage/$arm-tx.csv" || :)
    tx5=$(grep -c "^tx,$arm,[0-9]*,5," "$stage/$arm-tx.csv" || :)
    [ "$((tx5 + tx6))" = 100 ]
    case "$arm" in
      A) [ "$tx5" = 0 ] && [ "$tx6" = 100 ] ;;
      B) [ "$tx6" = 0 ] && [ "$tx5" = 100 ] ;;
      C) [ "$tx5" = 50 ] && [ "$tx6" = 50 ] ;;
    esac
    awk -F, -v arm="$arm" '
        $1 == "tx" { if ($2 != arm || $3 !~ /^[0-9]+$/ || $3 < 0 ||
            $3 >= 100 || seen[$3]++ ||
            $4 != (arm == "A" ? 6 : arm == "B" ? 5 : $3 % 2 ? 5 : 6)) exit 1;
            n++ }
        END { if (n != 100) exit 1 }
    ' "$stage/$arm-tx.csv"
    grep -q "matched_udp_summary role=tx arm=$arm path=0 epochs=100 .* sent5=$tx5 sent6=$tx6 .* exit=0" "$stage/$arm-tx.err"
    for path in 6 5; do
        [ -f "$stage/$arm-rx$path.csv" ] || continue
        count=$(grep -c "^rx,$arm,[0-9]*,$path," "$stage/$arm-rx$path.csv" || :)
        eval "sent=\$tx$path expected_index=\$idx$path"
        [ "$count" = "$sent" ]
        awk -F, -v path="$path" -v arm="$arm" -v expected="$sent" '
            FNR==NR { if ($1=="tx" && $2==arm && $4==path) sent[$3]++; next }
            $1=="rx" { if ($2!=arm || $4!=path || sent[$3]!=1 || got[$3]++) exit 1; n++ }
            END { if (n!=expected) exit 1 }
        ' "$stage/$arm-tx.csv" "$stage/$arm-rx$path.csv"
        grep -q "matched_udp_summary role=rx arm=$arm path=$path epochs=100 .* accepted=$count .* duplicates=0 rejected=0 .* exit=0" "$stage/$arm-rx$path.err"
        awk -F, -v want="$expected_index" '$1=="rx" && $6!=want {exit 1}' "$stage/$arm-rx$path.csv"
    done
    echo "arm_${arm}_bounded=passed"
}
for arm in A B C; do
    start_rx "$arm"
    target=$(target_ns)
    "$helper" tx "$arm" "$nonce" "$brindex" "$target" 100000000 100 \
        > "$stage/$arm-tx.csv" 2> "$stage/$arm-tx.err" & tx=$!
    finish_rx "$arm"
done
echo c_half_split=passed

# The fourth receive window is deliberately invalid. All three mutants must
# be counted, and a confirmed accepted epoch is duplicated after TX ends.
ip netns exec "$ns" "$helper" rx C 6 "$nonce" "$idx6" 100 \
    > "$stage/mutant-rx.csv" 2> "$stage/mutant-rx.err" & rx6=$!
sleep 1
grep -q '# ready=1 role=rx arm=C path=6' "$stage/mutant-rx.csv"
target=$(target_ns)
"$helper" tx C "$nonce" "$brindex" "$target" 100000000 100 \
    > "$stage/mutant-tx.csv" 2> "$stage/mutant-tx.err" & tx=$!
set +e
wait "$tx"; txrc=$?; tx=
set -e
[ "$txrc" = 0 ]
grep -q '^rx,C,0,6,' "$stage/mutant-rx.csv"
"$injector" nonce "$nonce" "$brindex"
"$injector" path "$nonce" "$brindex"
"$injector" wrongport "$nonce" "$brindex"
"$injector" duplicate "$nonce" "$brindex"
set +e
wait "$rx6"; rxrc=$?; rx6=
set -e
[ "$rxrc" = 3 ]
grep -q 'duplicates=1 rejected=3 .* exit=3' "$stage/mutant-rx.err"
echo nonce_path_tuple_duplicate_late=passed

# Full FIFO plus an exact identity and independent local watchdog: a frozen
# receiver must be terminated, reaped, and unable to claim a completed arm.
mkfifo "$stage/blocked.fifo"
exec 9<>"$stage/blocked.fifo"
ip netns exec "$ns" sh -c 'echo "$$" > "$1"; exec "$2" rx A 6 "$3" "$4" 2000' \
    sh "$stage/blocked.pid" "$helper" "$badnonce" "$idx6" \
    > "$stage/blocked.fifo" 2> "$stage/blocked-rx.err" & rx6=$!
sleep 1
blocked_pid=$(cat "$stage/blocked.pid")
case "$blocked_pid" in ''|*[!0-9]*) exit 2;; esac
blocked_start=$(awk 'NF>=22 {print $22}' "/proc/$blocked_pid/stat")
case "$blocked_start" in ''|*[!0-9]*) exit 2;; esac
blocked_exe=$(readlink "/proc/$blocked_pid/exe") || exit 2
[ "$blocked_exe" = "$helper" ] || exit 2
blocked_cmd=$(tr '\000' ' ' < "/proc/$blocked_pid/cmdline") || exit 2
[ "$blocked_cmd" = "$helper rx A 6 $badnonce $idx6 2000 " ] ||
    { echo blocked_helper_identity_mismatch >&2; exit 2; }
(
    attempt=0
    while [ "$attempt" -lt 25 ]; do
        attempt=$((attempt + 1))
        pipe_state=$(timeout 2 "$injector" pipe-state "$stage/blocked.fifo") || exit 2
        set -- $pipe_state
        [ "$#" = 2 ] || exit 2
        if [ "$1" -ge "$(( $2 * 3 / 4 ))" ]; then
            [ -r "/proc/$blocked_pid/stat" ] || exit 2
            seen=$(awk 'NF>=22 {print $22}' "/proc/$blocked_pid/stat")
            [ "$seen" = "$blocked_start" ] || exit 2
            [ "$(readlink "/proc/$blocked_pid/exe")" = "$helper" ] || exit 2
            [ "$(tr '\000' ' ' < "/proc/$blocked_pid/cmdline")" = "$blocked_cmd" ] || exit 2
            kill -TERM "$blocked_pid" || exit 2
            echo 'fifo_near_full=passed exact_term=passed' > "$stage/blocked-watch.txt"
            exit 0
        fi
        sleep 1
    done
    echo fifo_not_full > "$stage/blocked-watch.txt"
    exit 2
) & watcher=$!
target=$(target_ns)
"$helper" tx A "$badnonce" "$brindex" "$target" 6000000 2000 \
    > "$stage/blocked-tx.csv" 2> "$stage/blocked-tx.err" & tx=$!
set +e
wait "$watcher"; wrc=$?; watcher=
if [ "$wrc" != 0 ]; then kill -TERM "$blocked_pid" 2>/dev/null || :; fi
wait "$tx"; txrc=$?; tx=
wait "$rx6"; rxrc=$?; rx6=
set -e
[ "$wrc" = 0 ] && { [ "$txrc" = 0 ] || [ "$txrc" = 3 ]; } &&
    [ "$rxrc" = 143 ]
grep -qx 'fifo_near_full=passed exact_term=passed' "$stage/blocked-watch.txt"
if [ -e "/proc/$blocked_pid/stat" ]; then
    [ -r "/proc/$blocked_pid/stat" ] || exit 2
    after_start=$(awk 'NF>=22 {print $22}' "/proc/$blocked_pid/stat") || exit 2
    case "$after_start" in ''|*[!0-9]*) exit 2;; esac
    [ "$after_start" != "$blocked_start" ] || exit 2
fi
exec 9>&-
echo blocked_output_exact_termination=passed
echo fixture=passed

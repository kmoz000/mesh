#!/bin/sh
# Disposable QEMU/OpenWrt namespace fixture; never run on T2.
set -eu
logger=$1 injector=$2 stage=$3
sentinel=/tmp/wmesh-disposable-vm-authorized
ns=t2ic$$
nonce=0123456789abcdeffedcba9876543210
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
   [ ! -x "$logger" ] || [ ! -x "$injector" ]; then
    echo disposable_qemu_preflight_failed >&2; exit 2
fi
active= reader= timer=
cleanup() {
    for pid in "$active" "$reader" "$timer"; do
        [ -z "$pid" ] || kill "$pid" 2>/dev/null || :
    done
    ip netns del "$ns" 2>/dev/null || :
    ip link del t2br 2>/dev/null || :
    ip link del t26p 2>/dev/null || :
    ip link del t25p 2>/dev/null || :
}
trap cleanup EXIT INT TERM
mkdir -m 0700 "$stage"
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
case "$brindex" in ''|*[!0-9]*) exit 2;; esac
ip route get 198.18.6.2 from 198.18.6.1 > "$stage/route6.txt"
ip route get 198.18.5.2 from 198.18.5.1 > "$stage/route5.txt"
grep -q 'dev t2br' "$stage/route6.txt"
grep -q 'dev t2br' "$stage/route5.txt"
grep -q 'from 198.18.5.1 dev t2br' "$stage/route5.txt"
echo disposable_namespace=passed

target_ns() {
    awk '{printf "%.0f\n", ($1 + 12.5) * 1000000000}' /proc/uptime
}
ready() {
    file=$1
    for n in $(seq 1 50); do
        grep -q '^# ready=1 ' "$file" 2>/dev/null && return 0
        kill -0 "$active" 2>/dev/null || return 1
        sleep 1
    done
    return 1
}
status_wait() {
    expected=$1
    set +e
    wait "$active"
    got=$?
    set -e
    active=
    [ "$got" -eq "$expected" ]
}
gap_ok() {
    awk -F, 'NR>2 && $5 != -1 {
       if (previous > 0 && $5-previous < 47500000) exit 1;
       previous=$5
    }' "$1"
}
receipt_ok() {
    file=$1
    [ "$(wc -l < "$file")" -eq 602 ]
    grep -q '^icmp_rtt_summary .* scheduled=600 ' "$2"
    gap_ok "$file"
}
target=$(target_ns)
"$logger" probe A "$nonce" "$brindex" "$target" \
    > "$stage/normal.csv" 2> "$stage/normal.err" & active=$!
ready "$stage/normal.csv"
ip netns exec "$ns" "$injector" one t26r 198.18.6.2 198.18.6.1 \
    > "$stage/wrong-tuple-inject.txt" 2>&1
grep -qx sent=1 "$stage/wrong-tuple-inject.txt"
ping -I t2br -c 1 -W 1 198.18.6.2 \
    > "$stage/wrong-nonce-ping.txt" 2>&1
status_wait 0
receipt_ok "$stage/normal.csv" "$stage/normal.err"
awk '{
    for (i=1; i<=NF; i++)
        if ($i ~ /^invalid=/) {
            split($i, parts, "=");
            if (parts[2] >= 1) good=1;
        }
} END {exit !good}' "$stage/normal.err"
awk -F, 'NR>2 && $8=="ok" {n++} END {exit n<598}' "$stage/normal.csv"
echo raw_socket_valid_and_aggregate_invalid=passed

target=$(target_ns)
"$logger" probe B "$nonce" "$brindex" "$target" \
    > "$stage/flood.csv" 2> "$stage/flood.err" & active=$!
ready "$stage/flood.csv"
"$injector" flood t2br 198.18.5.1 198.18.5.2 \
    > "$stage/flood-inject.out" 2> "$stage/flood-inject.err"
grep -qx sent=12000 "$stage/flood-inject.out"
status_wait 2
receipt_ok "$stage/flood.csv" "$stage/flood.err"
grep -q 'flooded=1 ' "$stage/flood.err"
echo flood_terminal_inconclusive=passed

target=$(target_ns)
"$logger" probe C "$nonce" "$brindex" "$target" \
    > "$stage/slip.csv" 2> "$stage/slip.err" & active=$!
ready "$stage/slip.csv"
sleep 3
kill -STOP "$active"
sleep 1
kill -CONT "$active"
status_wait 3
receipt_ok "$stage/slip.csv" "$stage/slip.err"
grep -q 'missed_epoch=[1-9]' "$stage/slip.err"
awk -F, 'NR>2 && $1<10 && $8=="ok" {
    if ($3==5) five++;
    if ($3==6) six++;
} END {exit five<1 || six<1}' "$stage/slip.csv"
echo slip_no_burst=passed

target=$(target_ns)
"$logger" probe A "$nonce" "$brindex" "$target" \
    > "$stage/term.csv" 2> "$stage/term.err" & active=$!
ready "$stage/term.csv"
kill -TERM "$active"
status_wait 2
receipt_ok "$stage/term.csv" "$stage/term.err"
grep -q ',interrupted$' "$stage/term.csv"
echo signal_terminal_inconclusive=passed

mkfifo "$stage/block.fifo"
"$injector" holdfifo "$stage/block.fifo" > "$stage/fifo-reader.txt" &
reader=$!
target=$(target_ns)
"$logger" probe A "$nonce" "$brindex" "$target" \
    > "$stage/block.fifo" 2> "$stage/block.err" & active=$!
for n in $(seq 1 15); do
    grep -qx fifo_ready_consumed "$stage/fifo-reader.txt" 2>/dev/null && break
    kill -0 "$active" 2>/dev/null || exit 1
    sleep 1
done
grep -qx fifo_ready_consumed "$stage/fifo-reader.txt"
pid=$active
start=$(awk '{print $22}' "/proc/$pid/stat") || exit 1
case "$start" in ''|*[!0-9]*) exit 1;; esac
( sleep 37
  grep -qx 'fifo_full=4096' "$stage/fifo-reader.txt" || exit 1
  actual=$(awk '{print $22}' "/proc/$pid/stat" 2>/dev/null) || exit 1
  [ "$actual" = "$start" ] || exit 1
  comm=$(tr '\000' ' ' < "/proc/$pid/cmdline") || exit 1
  case "$comm" in "$logger probe A $nonce $brindex $target "*) :;; *) exit 1;; esac
  state=$(awk '{print $3}' "/proc/$pid/stat") || exit 1
  [ "$state" = S ] || exit 1
  call=$(cat "/proc/$pid/syscall") || exit 1
  set -- $call
  [ "$1" = 64 ] || exit 1
  actual=$(awk '{print $22}' "/proc/$pid/stat") || exit 1
  [ "$actual" = "$start" ] || exit 1
  printf 'pid=%s start=%s state=%s syscall=write\n' "$pid" "$start" "$state" \
      > "$stage/blocked-watch.txt" || exit 1
  kill -TERM "$pid" 2>/dev/null || exit 1
  echo watchdog_term=1 >> "$stage/blocked-watch.txt" || exit 1
  sleep 2
  actual=$(awk '{print $22}' "/proc/$pid/stat" 2>/dev/null) || exit 0
  if [ "$actual" = "$start" ]; then
      state=$(awk '{print $3}' "/proc/$pid/stat") || exit 1
      if [ "$state" != Z ] && [ "$state" != X ]; then
          kill -KILL "$pid" || exit 1
          echo watchdog_kill=1 >> "$stage/blocked-watch.txt"
      fi
  fi
) & timer=$!
set +e
wait "$timer"
timer_rc=$?
set -e
timer=
[ "$timer_rc" -eq 0 ]
grep -qx 'watchdog_term=1' "$stage/blocked-watch.txt"
gone=no
for n in 1 2 3 4 5; do
    if [ ! -e "/proc/$pid/stat" ]; then gone=yes; break; fi
    actual=$(awk '{print $22}' "/proc/$pid/stat") || exit 1
    state=$(awk '{print $3}' "/proc/$pid/stat") || exit 1
    case "$actual:$state" in "$start:Z"|"$start:X") gone=yes; break;; esac
    [ "$actual" = "$start" ] || exit 1
    sleep 1
done
[ "$gone" = yes ]
set +e
wait "$active"
blocked_rc=$?
set -e
active=
[ "$blocked_rc" -ne 0 ]
kill "$reader" 2>/dev/null || :
wait "$reader" 2>/dev/null || :
reader=
echo blocked_stdout_exact_watchdog=passed

ip netns del "$ns"
ip link del t2br
[ ! -e /sys/class/net/t2br ] && [ ! -e "/var/run/netns/$ns" ]
echo fixture=passed

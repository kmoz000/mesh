#!/bin/sh
# Disposable ARM/OpenWrt QEMU only. Never stage on a T2.
set -eu
helper=$1
probe=$2
stage=$3
sentinel=/tmp/wmesh-disposable-vm-authorized
ns=t2df$$
nonce=0123456789abcdeffedcba9876543210
overlap_ns() {
    start=$1
    [ "$3" -le "$start" ] || start=$3
    end=$2
    [ "$4" -ge "$end" ] || end=$4
    echo "$((end - start))"
}
[ "$(overlap_ns 100 200 300 400)" -le 0 ] ||
    { echo disjoint_overlap_bug >&2; exit 2; }
[ "$(overlap_ns 100 400 200 500)" = 200 ] ||
    { echo overlap_math_bug >&2; exit 2; }
[ "$(id -u)" = 0 ] && grep -qi openwrt /etc/os-release &&
[ -f "$sentinel" ] && [ ! -L "$sentinel" ] &&
[ "$(stat -c '%u:%a' "$sentinel")" = 0:600 ] &&
[ "$(cat "$sentinel")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] &&
[ ! -e /sys/class/net/wmbhsta0 ] && [ ! -e /sys/class/net/t2br ] &&
[ ! -e "$stage" ] && [ ! -e "/var/run/netns/$ns" ] &&
{ cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null |
  tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; } &&
ls /sys/bus/virtio/devices/virtio* >/dev/null 2>&1 &&
[ -x "$helper" ] && [ -x "$probe" ] || {
    echo disposable_qemu_preflight_failed >&2; exit 2;
}
rx6= rx5= tx6= tx5= watch=
is_decimal() {
    case "$1" in ''|*[!0-9]*) return 1;; *) return 0;; esac
}
target_after() {
    now=$("$helper" clock) || return 1
    is_decimal "$now" || return 1
    echo "$((now + 1500000000))"
}
matches_pid() {
    is_decimal "$1" && is_decimal "$2" && [ -n "$3" ] &&
    [ -r "/proc/$1/stat" ] && [ -r "/proc/$1/cmdline" ] || return 1
    seen_start=$(awk 'NF >= 22 {print $22}' "/proc/$1/stat") || return 1
    seen_cmdline=$(tr '\000' ' ' < "/proc/$1/cmdline") || return 1
    is_decimal "$seen_start" && [ -n "$seen_cmdline" ] &&
    [ "$seen_start" = "$2" ] && [ "$seen_cmdline" = "$3" ]
}
cleanup() {
    if [ -n "${wrapper_start:-}" ]; then
        if [ -n "${blocked_pid:-}" ] &&
           matches_pid "$blocked_pid" "$blocked_start" "$cmdline"; then
            kill -TERM "$blocked_pid" 2>/dev/null || :
        fi
        if [ -n "$rx6" ] && [ "$rx6" != "${blocked_pid:-}" ] &&
           matches_pid "$rx6" "$wrapper_start" "$wrapper_cmdline"; then
            kill -TERM "$rx6" 2>/dev/null || :
        fi
        rx6=
    fi
    for pid in "$watch" "$tx5" "$tx6" "$rx5" "$rx6"; do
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
# VM-only: avoid ARP flux between two unbridged relay interfaces.
ip netns exec "$ns" sh -c 'echo 1 > /proc/sys/net/ipv4/conf/all/arp_ignore'
brindex=$(cat /sys/class/net/t2br/ifindex)
idx6=$(ip netns exec "$ns" cat /sys/class/net/t26r/ifindex)
idx5=$(ip netns exec "$ns" cat /sys/class/net/t25r/ifindex)
ip route get 198.18.6.2 from 198.18.6.1 > "$stage/route6.txt"
ip route get 198.18.5.2 from 198.18.5.1 > "$stage/route5.txt"
grep -q 'dev t2br' "$stage/route6.txt"
grep -q 'dev t2br' "$stage/route5.txt"

if ip netns exec "$ns" "$helper" rx 6 "$nonce" "$idx5" \
    > "$stage/wrong-ifindex.out" 2> "$stage/wrong-ifindex.err"; then
    echo wrong_ifindex_accepted >&2; exit 1
fi
! grep -q 'ready=1' "$stage/wrong-ifindex.out"
echo wrong_ifindex_refused=passed

# A target already elapsed is rejected before binding or announcing readiness.
past_target=$("$helper" clock)
if "$helper" tx 6 "$nonce" "$brindex" "$past_target" \
    > "$stage/past-target.csv" 2> "$stage/past-target.err"; then
    echo past_target_accepted >&2; exit 1
fi
! grep -q 'ready=1' "$stage/past-target.csv"
echo elapsed_start_target_refused=passed

ip netns exec "$ns" "$helper" rx 6 "$nonce" "$idx6" \
    > "$stage/rx6.csv" 2> "$stage/rx6.err" & rx6=$!
ip netns exec "$ns" "$helper" rx 5 "$nonce" "$idx5" \
    > "$stage/rx5.csv" 2> "$stage/rx5.err" & rx5=$!
sleep 1
grep -q 'ready=1 role=rx flow=6' "$stage/rx6.csv"
grep -q 'ready=1 role=rx flow=5' "$stage/rx5.csv"
echo dual_distinct_ip_same_port_bind=passed
shared_target=$(target_after)
"$helper" tx 6 "$nonce" "$brindex" "$shared_target" > "$stage/tx6.csv" 2> "$stage/tx6.err" & tx6=$!
"$helper" tx 5 "$nonce" "$brindex" "$shared_target" > "$stage/tx5.csv" 2> "$stage/tx5.err" & tx5=$!
set +e
wait "$tx6"; tx6_status=$?; tx6=
wait "$tx5"; tx5_status=$?; tx5=
wait "$rx6"; rx6_status=$?; rx6=
wait "$rx5"; rx5_status=$?; rx5=
set -e
printf 'tx6=%s tx5=%s rx6=%s rx5=%s\n' \
    "$tx6_status" "$tx5_status" "$rx6_status" "$rx5_status" \
    > "$stage/positive-status.txt"
for band in 6 5; do
    rx_count=$(sed -n 's/.* packets=\([0-9][0-9]*\) bytes=.*/\1/p' "$stage/rx$band.err")
    tx_count=$(sed -n 's/.* packets=\([0-9][0-9]*\) bytes=.*/\1/p' "$stage/tx$band.err")
    test -n "$rx_count" && test -n "$tx_count"
    # VM plumbing floor only. Production still requires >=4000 packets/10s.
    [ "$rx_count" -ge 3000 ] && [ "$rx_count" -le 4167 ]
    [ "$tx_count" -ge 3000 ] && [ "$tx_count" -le 4167 ]
    eval "rx_status=\$rx${band}_status tx_status=\$tx${band}_status"
    for role in rx tx; do
        eval "count=\$${role}_count status=\$${role}_status"
        expected_ifindex=$brindex
        if [ "$role" = rx ]; then
            expected_ifindex=$idx6
            [ "$band" != 5 ] || expected_ifindex=$idx5
        fi
        expected=3; [ "$count" -lt 4000 ] || expected=0
        [ "$status" = "$expected" ]
        grep -q "^dualflow_summary role=$role flow=$band ifindex=$expected_ifindex .* packets=$count .*duplicates=0 rejected=0 .*exit=$expected\$" \
            "$stage/$role$band.err"
        test "$(grep -c "^$role,$band," "$stage/$role$band.csv")" = "$count"
    done
    [ "$((rx_count * 100))" -ge "$((tx_count * 99))" ]
done
awk -F, -v i="$idx6" '$1=="rx" && $5 != i {exit 1}' "$stage/rx6.csv"
awk -F, -v i="$idx5" '$1=="rx" && $5 != i {exit 1}' "$stage/rx5.csv"
first6=$(sed -n 's/.* first_mono_ns=\([0-9][0-9]*\) .*/\1/p' "$stage/rx6.err")
last6=$(sed -n 's/.* last_mono_ns=\([0-9][0-9]*\) .*/\1/p' "$stage/rx6.err")
first5=$(sed -n 's/.* first_mono_ns=\([0-9][0-9]*\) .*/\1/p' "$stage/rx5.err")
last5=$(sed -n 's/.* last_mono_ns=\([0-9][0-9]*\) .*/\1/p' "$stage/rx5.err")
test -n "$first6" && test -n "$last6" && test -n "$first5" && test -n "$last5"
[ "$(overlap_ns "$first6" "$last6" "$first5" "$last5")" -ge 8000000000 ]
for band in 6 5; do
    first=$(sed -n 's/.* first_mono_ns=\([0-9][0-9]*\) .*/\1/p' "$stage/tx$band.err")
    last=$(sed -n 's/.* last_mono_ns=\([0-9][0-9]*\) .*/\1/p' "$stage/tx$band.err")
    test -n "$first" && test -n "$last"
    [ "$((last - first))" -ge 9000000000 ]
    [ "$((last - first))" -lt 10000000000 ]
    grep -q "target_mono_ns=$shared_target " "$stage/tx$band.err"
done
first_tx6=$(sed -n 's/.* first_mono_ns=\([0-9][0-9]*\) .*/\1/p' "$stage/tx6.err")
first_tx5=$(sed -n 's/.* first_mono_ns=\([0-9][0-9]*\) .*/\1/p' "$stage/tx5.err")
is_decimal "$first_tx6" && is_decimal "$first_tx5"
skew_ns=$((first_tx6 - first_tx5))
[ "$skew_ns" -ge 0 ] || skew_ns=$((-skew_ns))
[ "$skew_ns" -le 500000000 ]
echo shared_monotonic_sender_start=passed

# Pause an already-ready sender across a separate, roomy target: no burst.
missed_now=$("$helper" clock)
is_decimal "$missed_now"
missed_target=$((missed_now + 5000000000))
"$helper" tx 6 "$nonce" "$brindex" "$missed_target" \
    > "$stage/missed-target.csv" 2> "$stage/missed-target.err" & tx6=$!
attempt=0
until grep -q 'ready=1 role=tx flow=6' "$stage/missed-target.csv"; do
    [ "$attempt" -lt 3 ] || { echo missed_target_not_ready >&2; exit 1; }
    attempt=$((attempt + 1)); sleep 1
done
before_stop=$("$helper" clock)
is_decimal "$before_stop" && [ "$before_stop" -lt "$missed_target" ] ||
    { echo missed_target_expired_before_stop >&2; exit 1; }
kill -STOP "$tx6"
sleep 6
kill -CONT "$tx6"
if wait "$tx6"; then echo missed_target_sent >&2; exit 1; fi
tx6=
grep -Eq 'dualflow_start_target_missed=(before_wait|late_wakeup)' "$stage/missed-target.err"
! grep -q '^tx,6,' "$stage/missed-target.csv"
echo late_wakeup_refused=passed
echo dual_vm_plumbing_observed=passed

# A valid payload from the wrong UDP source port must be rejected.
ip netns exec "$ns" "$helper" rx 6 "$nonce" "$idx6" \
    > "$stage/wrong-source.csv" 2> "$stage/wrong-source.err" & rx6=$!
sleep 1
grep -q 'ready=1' "$stage/wrong-source.csv"
"$probe" wrong "$nonce"
if wait "$rx6"; then echo wrong_source_accepted >&2; exit 1; fi
rx6=
grep -q 'packets=0 .*rejected=1 .*exit=3' "$stage/wrong-source.err"
echo wrong_source_refused=passed

# Receiver must keep listening after all 4167 packets and catch a duplicate.
ip netns exec "$ns" "$helper" rx 6 "$nonce" "$idx6" \
    > "$stage/late-duplicate.csv" 2> "$stage/late-duplicate.err" & rx6=$!
sleep 1
late_target=$(target_after)
"$helper" tx 6 "$nonce" "$brindex" "$late_target" \
    > "$stage/late-tx.csv" 2> "$stage/late-tx.err" & tx6=$!
set +e
wait "$tx6"; late_tx_status=$?; tx6=
set -e
late_tx_count=$(sed -n 's/.* packets=\([0-9][0-9]*\) bytes=.*/\1/p' "$stage/late-tx.err")
test -n "$late_tx_count"
late_expected=3; [ "$late_tx_count" -lt 4000 ] || late_expected=0
[ "$late_tx_status" = "$late_expected" ]
grep -q "^dualflow_summary role=tx flow=6 .* packets=$late_tx_count .*exit=$late_expected\$" "$stage/late-tx.err"
grep -q '^rx,6,0,' "$stage/late-duplicate.csv"
"$probe" duplicate "$nonce"
if wait "$rx6"; then echo late_duplicate_accepted >&2; exit 1; fi
rx6=
grep -q 'duplicates=1 .*exit=3' "$stage/late-duplicate.err"
echo late_duplicate_refused=passed

# Invalid datagrams must exhaust the receiver scan cap.
ip netns exec "$ns" "$helper" rx 6 "$nonce" "$idx6" \
    > "$stage/scan-cap.csv" 2> "$stage/scan-cap.err" & rx6=$!
sleep 1
"$probe" flood "$nonce"
if wait "$rx6"; then echo scan_cap_accepted >&2; exit 1; fi
rx6=
grep -q '^dualflow_scan_cap=hit' "$stage/scan-cap.err"
grep -q 'scanned=12000 .*exit=3' "$stage/scan-cap.err"
echo scan_cap_refused=passed

# Near-full unread FIFO with sender progress exercises watchdog cleanup.
# It does not by itself prove which write syscall the receiver was in.
mkfifo "$stage/blocked.fifo"
exec 9<>"$stage/blocked.fifo"
"$probe" pipe-cap > "$stage/fifo-capacity.txt" 2> "$stage/fifo-capacity.err"
grep -qx 'fifo_capacity=4096' "$stage/fifo-capacity.txt"
echo fifo_capacity_verified=passed
ip netns exec "$ns" sh -c 'echo "$$" > "$1"; exec "$2" rx 6 "$3" "$4"' \
    sh "$stage/blocked-helper.pid" "$helper" "$nonce" "$idx6" \
    > "$stage/blocked.fifo" 2> "$stage/blocked.err" & rx6=$!
sleep 1
blocked_pid=$(cat "$stage/blocked-helper.pid")
case "$blocked_pid" in ''|*[!0-9]*) echo bad_blocked_pid >&2; exit 1;; esac
cmdline=$(tr '\000' ' ' < "/proc/$blocked_pid/cmdline")
case "$cmdline" in
    *"t2-dualflow-vm rx 6 $nonce $idx6"*) : ;;
    *) echo blocked_pid_not_helper >&2; exit 1 ;;
esac
blocked_start=$(awk 'NF >= 22 {print $22}' "/proc/$blocked_pid/stat")
wrapper_start=$(awk 'NF >= 22 {print $22}' "/proc/$rx6/stat")
wrapper_cmdline=$(tr '\000' ' ' < "/proc/$rx6/cmdline")
is_decimal "$blocked_start" && is_decimal "$wrapper_start" &&
    [ -n "$cmdline" ] && [ -n "$wrapper_cmdline" ] ||
    { echo tracked_proc_malformed >&2; exit 1; }
(
    observed=0
    attempt=0
    while [ "$attempt" -lt 12 ]; do
        attempt=$((attempt + 1))
        if matches_pid "$blocked_pid" "$blocked_start" "$cmdline"; then
            first=$($probe pipe-state) ||
                { echo fifo_occupancy_unavailable > "$stage/blocked-watch.txt"; exit 1; }
            set -- $(printf '%s' "$first" | tr ',' ' ')
            [ "$#" = 3 ] || { echo fifo_occupancy_malformed > "$stage/blocked-watch.txt"; exit 1; }
            first_ns=$1 first_cap=$2 first_unread=$3
            first_state=$(awk '{print $3}' "/proc/$blocked_pid/stat")
            if [ "$first_cap" = 4096 ] && [ "$first_unread" -ge 3072 ] &&
               { [ "$first_state" = S ] || [ "$first_state" = D ]; }; then
                sleep 1
                matches_pid "$blocked_pid" "$blocked_start" "$cmdline" ||
                    { echo tracked_process_changed > "$stage/blocked-watch.txt"; exit 1; }
                second=$($probe pipe-state) ||
                    { echo fifo_occupancy_unavailable > "$stage/blocked-watch.txt"; exit 1; }
                set -- $(printf '%s' "$second" | tr ',' ' ')
                [ "$#" = 3 ] || { echo fifo_occupancy_malformed > "$stage/blocked-watch.txt"; exit 1; }
                second_ns=$1 second_cap=$2 second_unread=$3
                second_state=$(awk '{print $3}' "/proc/$blocked_pid/stat")
                printf '%s,%s,%s,%s\n%s,%s,%s,%s\n' \
                    "$first" "$first_state" "$blocked_pid" "$blocked_start" \
                    "$second" "$second_state" "$blocked_pid" "$blocked_start" \
                    > "$stage/blocked-samples.csv"
                if [ "$second_cap" = 4096 ] &&
                   [ "$second_unread" = "$first_unread" ] &&
                   [ "$second_ns" -gt "$first_ns" ] &&
                   { [ "$second_state" = S ] || [ "$second_state" = D ]; } &&
                   matches_pid "$blocked_pid" "$blocked_start" "$cmdline"; then
                    cat "/proc/$blocked_pid/wchan" > "$stage/blocked-wchan.txt" 2>/dev/null || :
                    observed=1
                    break
                fi
            fi
        fi
        sleep 1
    done
    [ "$observed" = 1 ] || { echo near_full_fifo_not_observed > "$stage/blocked-watch.txt"; exit 1; }
    matches_pid "$blocked_pid" "$blocked_start" "$cmdline" &&
    matches_pid "$rx6" "$wrapper_start" "$wrapper_cmdline" ||
        { echo tracked_process_changed > "$stage/blocked-watch.txt"; exit 1; }
    kill -TERM "$blocked_pid" ||
        { echo helper_term_failed > "$stage/blocked-watch.txt"; exit 1; }
    if [ "$rx6" != "$blocked_pid" ]; then
        matches_pid "$rx6" "$wrapper_start" "$wrapper_cmdline" &&
        kill -TERM "$rx6" ||
            { echo wrapper_term_failed > "$stage/blocked-watch.txt"; exit 1; }
    fi
    echo 'near_full_fifo_stable=passed term_receipt=passed' > "$stage/blocked-watch.txt"
) & watch=$!
blocked_target=$(target_after)
"$helper" tx 6 "$nonce" "$brindex" "$blocked_target" \
    > "$stage/blocked-tx.csv" 2> "$stage/blocked-tx.err" & tx6=$!
set +e
wait "$watch"; watch_status=$?
set -e
watch=
[ "$watch_status" = 0 ] || { echo blocked_watcher_failed >&2; exit 1; }
grep -qx 'near_full_fifo_stable=passed term_receipt=passed' "$stage/blocked-watch.txt"
# Only wait after the exact wrapper is gone or a readable zombie; otherwise fail.
attempt=0
while [ "$attempt" -lt 3 ] && [ -e "/proc/$rx6" ]; do
    [ -r "/proc/$rx6/stat" ] || { echo wrapper_proc_unreadable >&2; exit 1; }
    [ "$(awk '{print $22}' "/proc/$rx6/stat")" = "$wrapper_start" ] ||
        { echo wrapper_pid_changed >&2; exit 1; }
    [ "$(awk '{print $3}' "/proc/$rx6/stat")" = Z ] && break
    attempt=$((attempt + 1))
    sleep 1
done
if [ -e "/proc/$rx6" ]; then
    [ -r "/proc/$rx6/stat" ] || { echo wrapper_proc_unreadable >&2; exit 1; }
    [ "$(awk '{print $22}' "/proc/$rx6/stat")" = "$wrapper_start" ] &&
    [ "$(awk '{print $3}' "/proc/$rx6/stat")" = Z ] ||
        { echo blocked_wrapper_survived >&2; exit 1; }
fi
set +e
wait "$rx6"; blocked_status=$?
set -e
[ "$blocked_status" = 143 ] || { echo blocked_exit_not_term >&2; exit 1; }
rx6=
set +e
wait "$tx6"; blocked_tx_status=$?
set -e
tx6=
blocked_tx_count=$(sed -n 's/.* packets=\([0-9][0-9]*\) bytes=.*/\1/p' "$stage/blocked-tx.err")
test -n "$blocked_tx_count" && [ "$blocked_tx_count" -ge 3000 ]
blocked_expected=3; [ "$blocked_tx_count" -lt 4000 ] || blocked_expected=0
[ "$blocked_tx_status" = "$blocked_expected" ]
sample_first=$(sed -n '1s/,.*//p' "$stage/blocked-samples.csv")
sample_second=$(sed -n '2s/,.*//p' "$stage/blocked-samples.csv")
test -n "$sample_first" && test -n "$sample_second"
awk -F, -v lo="$sample_first" -v hi="$sample_second" \
    '$1 == "tx" && $4 >= lo && $4 <= hi {n++} END {exit n >= 100 ? 0 : 1}' \
    "$stage/blocked-tx.csv"
echo near_full_fifo_with_tx_progress=passed
if [ -e "/proc/$blocked_pid" ]; then
    [ -r "/proc/$blocked_pid/stat" ] || { echo helper_proc_unreadable >&2; exit 1; }
    helper_stat=$(awk 'NF >= 22 {print $22 ":" $3}' "/proc/$blocked_pid/stat") ||
        { echo helper_proc_unreadable >&2; exit 1; }
    helper_seen_start=${helper_stat%%:*}
    helper_seen_state=${helper_stat#*:}
    case "$helper_seen_start" in ''|*[!0-9]*) echo helper_proc_malformed >&2; exit 1;; esac
    case "$helper_seen_state" in [A-Za-z]) : ;; *) echo helper_proc_malformed >&2; exit 1;; esac
    [ "$helper_seen_start" != "$blocked_start" ] ||
        { echo exact_observer_pid_survived >&2; exit 1; }
fi
exec 9>&-
echo stdout_hang_watchdog=passed
echo fixture=passed

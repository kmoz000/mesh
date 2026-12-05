#!/bin/sh
# Source-only disposable QEMU fixture. Never run on T2 hardware.
set -eu
[ "$#" -eq 6 ] || exit 2
leaf=$1 normal=$2 flood=$3 hang=$4 resistant=$5 expected_leaf_sha=$6
sentinel=/tmp/wmesh-disposable-vm-authorized
[ "$(id -u)" = 0 ] && grep -qi openwrt /etc/os-release || exit 2
[ -f "$sentinel" ] && [ ! -L "$sentinel" ] || exit 2
listing=$(ls -ldn "$sentinel") || exit 2
set -- $listing
[ "$1" = -rw------- ] && [ "$3" = 0 ] && [ "$4" = 0 ] || exit 2
[ "$(cat "$sentinel")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] || exit 2
for iface in wmbh0 wmbh1 wmbhsta0 wmbhsta1 eth5; do
    [ ! -e "/sys/class/net/$iface" ] || exit 2
done
{ cat /proc/device-tree/model /proc/device-tree/compatible \
      /sys/class/dmi/id/product_name 2>/dev/null | tr '\000' '\n' |
      grep -Eiq 'qemu|linux,dummy-virt'; } || exit 2
ls /sys/bus/virtio/devices/virtio* >/dev/null 2>&1 || exit 2
for binary in "$leaf" "$normal" "$flood" "$hang" "$resistant"; do
    [ -f "$binary" ] && [ ! -L "$binary" ] && [ -x "$binary" ] || exit 2
done
leaf_sha_line=$(sha256sum "$leaf") || exit 2
[ "${leaf_sha_line%% *}" = "$expected_leaf_sha" ] || exit 2
boot=$(cat /proc/sys/kernel/random/boot_id) || exit 2
echo vm_guard=passed

proc_state_start() {
    pid=$1
    raw=$(cat "/proc/$pid/stat") || return 1
    rest=${raw##*) }
    set -- $rest
    [ "$#" -ge 20 ] || return 1
    state=$1
    shift 19
    case "$1" in ''|*[!0-9]*) return 1;; esac
    printf '%s %s\n' "$state" "$1"
}
wait_file() {
    file=$1; i=0
    while [ ! -s "$file" ] && [ "$i" -lt 3 ]; do sleep 1; i=$((i+1)); done
    [ -s "$file" ]
}
terminal() {
    pid=$1; start=$2
    [ ! -e "/proc/$pid" ] && return 0
    pair=$(proc_state_start "$pid") || return 1
    set -- $pair
    [ "$2" != "$start" ] || [ "$1" = Z ] || [ "$1" = X ]
}
setup_case() {
    caseid=$1; mock=$2
    nonce=$(printf '%032d' "$caseid")
    stage=/tmp/wmesh-matched-clock-abi-$nonce
    [ ! -e "$stage" ] && [ ! -L "$stage" ] || exit 2
    mkdir -m 700 "$stage"
    cp "$leaf" "$stage/leaf"
    cp "$mock" "$stage/udp-clock"
    chmod 700 "$stage/leaf" "$stage/udp-clock"
    staged_sha_line=$(sha256sum "$stage/leaf") || exit 2
    [ "${staged_sha_line%% *}" = "$expected_leaf_sha" ] || exit 2
    staged_listing=$(ls -ldn "$stage/leaf") || exit 2
    set -- $staged_listing
    [ "$1" = -rwx------ ] && [ "$2" = 1 ] && [ "$3" = 0 ] && [ "$4" = 0 ] || exit 2
    mkfifo "$stage/gate"
}
launch_guardian() {
    sh -c '
      set -eu
      stage=$1; boot=$2; nonce=$3
      parent=$$
      raw=$(cat "/proc/$parent/stat") || exit 2
      rest=${raw##*) }; set -- $rest
      [ "$#" -ge 20 ] || exit 2
      shift 19; start=$1
      exec 3<> "$stage/gate"
      "$stage/leaf" "$stage" "$boot" "$nonce" root-udp "$parent" "$start" 3<&3 &
      child=$!
      printf "%s\n" "$child" > "$stage/child.pid"
      i=0
      while [ "$i" -lt 3 ]; do
        receipt=$(cat "$stage/child.root-udp.owner" 2>/dev/null || :)
        set -- $receipt
        [ "$#" -eq 4 ] && [ "$3" = "$child" ] && break
        sleep 1; i=$((i+1))
      done
      [ "$#" -eq 4 ] && [ "$1" = "$boot" ] && [ "$2" = "$nonce" ] &&
        [ "$3" = "$child" ] || exit 2
      owner_start=$4
      case "$owner_start" in ""|*[!0-9]*) exit 2;; esac
      live_raw=$(cat "/proc/$child/stat") || exit 2
      live_rest=${live_raw##*) }; set -- $live_rest
      [ "$#" -ge 20 ] && [ "$1" != Z ] && [ "$1" != X ] || exit 2
      shift 19
      [ "$1" = "$owner_start" ] || exit 2
      printf G >&3
      printf "released\n" > "$stage/released"
      set +e; wait "$child"; rc=$?; set -e
      printf "%s\n" "$rc" > "$stage/child.exit"
    ' _ "$stage" "$boot" "$nonce" > "$stage/guardian.stdout" 2> "$stage/guardian.stderr" &
    guardian=$!
    wait_file "$stage/child.root-udp.owner" || exit 2
    receipt=$(cat "$stage/child.root-udp.owner") || exit 2
    set -- $receipt
    [ "$#" -eq 4 ] && [ "$1" = "$boot" ] && [ "$2" = "$nonce" ] || exit 2
    child_pid=$3; child_start=$4
    case "$child_pid:$child_start" in *[!0-9:]*|:|*:) exit 2;; esac
    wait_file "$stage/released" || exit 2
}
size_ok() {
    for suffix in stdout stderr owner; do
        file=$stage/child.root-udp.$suffix
        [ -f "$file" ] && [ ! -L "$file" ] || return 1
        listing=$(ls -ldn "$file") || return 1
        set -- $listing
        [ "$1" = -rw------- ] && [ "$2" = 1 ] && [ "$3" = 0 ] && [ "$4" = 0 ] || return 1
        bytes=$(wc -c < "$file") || return 1
        [ "$bytes" -le 4096 ] || return 1
    done
}
wait_guardian() {
    set +e; wait "$guardian"; guard_rc=$?; set -e
    [ "$guard_rc" -eq 0 ] && terminal "$child_pid" "$child_start" && size_ok
}

setup_case 1 "$normal"
launch_guardian
wait_guardian
[ "$(cat "$stage/child.exit")" = 0 ] || exit 2
[ "$(cat "$stage/child.root-udp.stdout")" = 123456789 ] || exit 2
[ "$(wc -c < "$stage/child.root-udp.stdout")" -eq 10 ] || exit 2
[ ! -s "$stage/child.root-udp.stderr" ] || exit 2
echo normal_clock=passed

setup_case 2 "$flood"
launch_guardian
wait_guardian
[ "$(cat "$stage/child.exit")" != 0 ] || exit 2
size_ok
echo output_cap=passed

setup_case 3 "$hang"
launch_guardian
wait_guardian
[ "$(cat "$stage/child.exit")" != 0 ] || exit 2
echo interruptible_hang_alarm=passed

setup_case 4 "$hang"
launch_guardian
kill -STOP "$guardian"
sleep 4
terminal "$child_pid" "$child_start" || exit 2
kill -CONT "$guardian"
wait_guardian
[ "$(cat "$stage/child.exit")" != 0 ] || exit 2
echo guardian_stop_alarm=passed

setup_case 5 "$resistant"
launch_guardian
kill -KILL "$guardian"
set +e; wait "$guardian"; set -e
i=0
while ! terminal "$child_pid" "$child_start" && [ "$i" -lt 5 ]; do
    sleep 1; i=$((i+1))
done
terminal "$child_pid" "$child_start" || exit 2
size_ok
printf 'guardian_killed_child_terminal_or_zombie; stage_retained\n' > "$stage/quarantine"
echo guardian_kill_pdeath=passed
echo guardian_kill_quarantine=passed
echo fixture=passed

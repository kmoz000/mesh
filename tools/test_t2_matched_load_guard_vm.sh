#!/bin/sh
# Disposable OpenWrt/QEMU only. No UDP or RTT helper is executed.
set -eu
umask 077
guard_src=$1
init_src=$2
out=$3
trial=aa55aa55aa55aa55aa55aa55aa55aa55
stage=/tmp/wmesh-matched-service-v1-root-$trial
state=/tmp/run/wmesh-matched-service-v1-root-$trial
service=wmesh-matched-service-v1-root-$trial-watch
boot=$(cat /proc/sys/kernel/random/boot_id)
sentinel=/tmp/wmesh-disposable-vm-authorized
[ "$(cat "$sentinel")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] || exit 2
{ cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null |
  tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; } || exit 2
[ ! -e /sys/class/net/wmbhsta0 ] && [ ! -e /sys/class/net/wmbhsta1 ] || exit 2
mkdir -m 0700 "$out" "$stage"
fail() { printf 'load_guard_vm_error=%s\n' "$1" >&2; exit 2; }
pair() {
    [ -r "/proc/$1/stat" ] || return 1
    line=$(cat "/proc/$1/stat") || return 1
    tail=${line##*) }; set -- $tail
    [ "$#" -ge 20 ] || return 1
    code=$1; shift 19
    printf '%s %s\n' "$code" "$1"
}
gone() {
    [ ! -e "/proc/$1" ] && return 0
    value=$(pair "$1") || return 1
    read -r code actual <<EOF
$value
EOF
    [ "$actual" != "$2" ] || [ "$code" = Z ] || [ "$code" = X ]
}
snapshot() {
    label=$1
    read -r rb rn pid start < "$state/watch.ready" || fail receipt_read
    [ "$rb" = "$boot" ] && [ "$rn" = "$trial" ] || fail receipt_identity
    listing=$(ubus -S call service list "{\"name\":\"$service\"}") || fail ubus_read
    procd_pid=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.pid") || fail ubus_pid
    [ "$procd_pid" = "$pid" ] || fail procd_receipt_mismatch
    value=$(pair "$pid") || fail proc_read
    read -r code observed_start <<EOF
$value
EOF
    [ "$observed_start" = "$start" ] && [ "$code" != Z ] && [ "$code" != X ] || fail proc_identity
    printf '%s\n' "$listing" > "$out/$label.ubus.json"
    cat "/proc/$pid/stat" > "$out/$label.proc.stat"
    cp "$state/watch.ready" "$out/$label.ready"
    printf '%s %s\n' "$pid" "$start" > "$out/$label.pair"
}
wait_generation() {
    expected=$1
    prior_pid=$2
    i=0
    until [ -f "$state/watch.gen.$expected" ] &&
          [ -f "$state/watch.ready" ] &&
          [ "$(awk '{print $3}' "$state/watch.ready")" != "$prior_pid" ]; do
        i=$((i+1)); [ "$i" -le 20 ] || fail respawn_timeout
        sleep 1
    done
}
mock=$out/no-traffic-helper
printf '#!/bin/sh\nexit 0\n' > "$mock"
chmod 0755 "$mock"
sum=$(sha256sum "$mock"); sum=${sum%% *}
sed -e "s/^expected_sha=.*/expected_sha=$sum/" \
    -e "s/^expected_rtt_sha=.*/expected_rtt_sha=$sum/" \
    "$guard_src" > "$stage/guard.sh"
sed "s/@TRIAL@/$trial/g" "$init_src" > "$stage/$service"
cp "$mock" "$stage/t2-matched-service-udp"
cp "$mock" "$stage/t2-matched-service-icmp-rtt"
chmod 0755 "$stage/guard.sh" "$stage/$service" \
    "$stage/t2-matched-service-udp" "$stage/t2-matched-service-icmp-rtt"
ip addr add 10.98.99.1/30 dev br-lan
ip addr add 10.99.99.1/30 dev br-lan
index=$(cat /sys/class/net/br-lan/ifindex)
mkdir -m 0700 "$out/fake"
cat > "$out/fake/ubus" <<'MOCK_UBUS'
#!/bin/sh
printf '%s\n' '{"foreign":{}}'
MOCK_UBUS
chmod 0755 "$out/fake/ubus"
if PATH="$out/fake:$PATH" "$stage/guard.sh" preflight root "$trial" \
    "$boot" "$trial" "$index" "$index" A 1920000 5208 > "$out/foreign.stdout" 2> "$out/foreign.stderr"; then
    fail foreign_service_accepted
fi
echo foreign_service_rejected=passed
"$stage/guard.sh" arm root "$trial" "$boot" "$trial" \
    "$index" "$index" A 1920000 5208 > "$out/arm.stdout" || fail arm
snapshot A
read -r a_pid a_start < "$out/A.pair"
kill -KILL "$a_pid" || fail kill_A
wait_generation 000002 "$a_pid"
gone "$a_pid" "$a_start" || fail A_alive
snapshot B
read -r b_pid b_start < "$out/B.pair"
kill -KILL "$b_pid" || fail kill_B
wait_generation 000003 "$b_pid"
gone "$b_pid" "$b_start" || fail B_alive
snapshot C
read -r c_pid c_start < "$out/C.pair"
for index in 1 2 3; do
    suffix=$(printf '%06d' "$index")
    cp "$state/watch.gen.$suffix" "$out/watch.gen.$suffix"
done
[ "$(cat "$state/watch.initial")" = "$(sed 's/ 000001 / /' "$state/watch.gen.000001")" ] || fail first_generation
[ "$(cat "$state/watch.ready")" = "$(sed 's/ 000003 / /' "$state/watch.gen.000003")" ] || fail highest_generation
echo three_generations=passed
kill -STOP "$c_pid" || fail stop_watcher
if "$stage/guard.sh" stop root "$trial" > "$out/stopped.stop.stdout" 2> "$out/stopped.stop.stderr"; then
    fail stopped_watcher_false_terminal
fi
[ ! -e "$state/disarmed" ] && [ ! -e "$state/stopped" ] || fail stopped_watcher_marker
kill -CONT "$c_pid" || fail resume_watcher
"$stage/guard.sh" stop root "$trial" > "$out/stop.stdout" || fail stop_retry
"$stage/guard.sh" verify root "$trial" > "$out/verify.stdout" || fail verify
"$stage/guard.sh" disarm root "$trial" > "$out/disarm.stdout" || fail disarm
gone "$a_pid" "$a_start" && gone "$b_pid" "$b_start" &&
    gone "$c_pid" "$c_start" || fail watcher_lingering
[ -f "$state/watch.freeze" ] && [ -f "$state/disarmed" ] &&
    [ ! -e "$state/active" ] && [ ! -L "$state/active" ] &&
    [ ! -e "$state/quarantine" ] && [ ! -L "$state/quarantine" ] || fail terminal_markers
read -r rb rn remove_pid remove_start < "$state/active.remove.owner" || fail remove_owner
gone "$remove_pid" "$remove_start" || fail remove_child_lingering
[ "$(cat "$state/active.remove.done")" = "$rb $rn $remove_pid $remove_start" ] || fail remove_done
[ "$(ubus -S call service list "{\"name\":\"$service\"}")" = '{}' ] || fail service_lingering
cp "$state/active.remove.intent" "$state/active.remove.owner" \
   "$state/active.remove.done" "$state/watch.freeze" "$state/disarmed" "$out/"
echo stopped_watcher_no_false_terminal=passed
echo bounded_unlink_terminal=passed
echo load_guard_vm=passed

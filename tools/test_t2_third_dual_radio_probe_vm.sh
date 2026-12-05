#!/bin/sh
# Disposable OpenWrt/QEMU procd fault fixture. Never run on a T2.
set -eu
actor_source=${1:?actor path}
init_source=${2:?init path}
actor_sha=e4af106448af5a4dce3b077e57401dab1cd67a6d2712fe23633e18551ed72320
init_sha=dc05dc6da5a8f3f0d21bbda11179ab23df0a023b52d9a3a250dc4ddf6889ad0b
sentinel=/tmp/wmesh-disposable-vm-authorized
[ "$(id -u)" = 0 ] && grep -qi openwrt /etc/os-release &&
[ -f "$sentinel" ] && [ ! -L "$sentinel" ] &&
[ "$(stat -c '%u:%a' "$sentinel")" = 0:600 ] &&
[ "$(cat "$sentinel")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] ||
    { echo disposable_openwrt_vm_required >&2; exit 1; }
if [ -e /sys/class/net/wmbhsta0 ] || [ -e /sys/class/net/wmbhsta1 ] ||
   [ -e /sys/class/net/eth5 ] ||
   lsmod | grep -Eq '^(wifi_3_0|qca_ol)[[:space:]]' ||
   ! { cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null |
       tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; } ||
   ! ls /sys/bus/virtio/devices/virtio* >/dev/null 2>&1; then
    echo virtual_hardware_not_verified >&2; exit 1
fi
command -v ubus >/dev/null && command -v procd >/dev/null &&
sleep 0.1 >/dev/null 2>&1 || { echo procd_or_fractional_sleep_missing >&2; exit 1; }
real_iptables=$(command -v iptables) || { echo real_iptables_missing >&2; exit 1; }
real_chain=WMESH_DUAL_VM_TST
[ -z "$("$real_iptables" -w 2 -S "$real_chain" 2>/dev/null || :)" ] || { echo real_chain_collision >&2; exit 1; }
"$real_iptables" -w 2 -N "$real_chain" || { echo real_chain_create_failed >&2; exit 1; }
real_cleanup() {
    "$real_iptables" -w 2 -F "$real_chain" >/dev/null 2>&1 || :
    "$real_iptables" -w 2 -X "$real_chain" >/dev/null 2>&1 || :
}
trap real_cleanup EXIT
"$real_iptables" -w 2 -I "$real_chain" 1 -o wmbhsta0 -s 10.98.99.2/32 -d 10.98.99.1/32 -p icmp --icmp-type echo-request -m comment --comment wmesh-third-dual-radio-6g-v1 -j DROP
"$real_iptables" -w 2 -I "$real_chain" 2 -o wmbhsta1 -s 10.99.99.2/32 -d 10.99.99.1/32 -p icmp --icmp-type echo-request -m comment --comment wmesh-third-dual-radio-5g-v1 -j DROP
real_lines=$("$real_iptables" -w 2 -S "$real_chain") || exit 1
printf '%s\n' "$real_lines" | sed -n '2p' | grep -Fq -- 'wmesh-third-dual-radio-6g-v1' || exit 1
printf '%s\n' "$real_lines" | sed -n '3p' | grep -Fq -- 'wmesh-third-dual-radio-5g-v1' || exit 1
"$real_iptables" -w 2 -C "$real_chain" -o wmbhsta0 -s 10.98.99.2/32 -d 10.98.99.1/32 -p icmp --icmp-type echo-request -m comment --comment wmesh-third-dual-radio-6g-v1 -j DROP
"$real_iptables" -w 2 -C "$real_chain" -o wmbhsta1 -s 10.99.99.2/32 -d 10.99.99.1/32 -p icmp --icmp-type echo-request -m comment --comment wmesh-third-dual-radio-5g-v1 -j DROP
real_cleanup
trap - EXIT
echo dual_vm_real_iptables_roundtrip=passed
stage=/tmp/wmesh-third-dual-radio-probe-loss
state=/tmp/run/wmesh-third-dual-radio-probe-loss
service=wmesh-third-dual-radio-probe-watch
init=$stage/$service
actor=$stage/trial.sh
[ -f "$actor_source" ] && [ -f "$init_source" ] &&
[ "$(sha256sum "$actor_source" | awk '{print $1}')" = "$actor_sha" ] &&
[ "$(sha256sum "$init_source" | awk '{print $1}')" = "$init_sha" ] &&
[ ! -e "$stage" ] && [ ! -e "$state" ] &&
[ "$(ubus -S call service list '{"name":"wmesh-third-dual-radio-probe-watch"}')" = '{}' ] ||
    { echo fixture_collision_or_source_missing >&2; exit 1; }
mkdir -m 0700 "$stage"
mkdir -m 0700 "$stage/mock"
fixture=$stage/mock
cp "$actor_source" "$actor"
[ "$(sha256sum "$actor_source" | awk '{print $1}')" = "$(sha256sum "$actor" | awk '{print $1}')" ] || exit 1
awk -v mock="$fixture" '{print} /procd_set_param command / {print "\tprocd_set_param env PATH=" mock ":/usr/sbin:/usr/bin:/sbin:/bin DUAL_VM_FIXTURE=" mock}' "$init_source" > "$init"
chmod 755 "$actor" "$init"
boot=$(cat /proc/sys/kernel/random/boot_id)
rule6='-A OUTPUT -o wmbhsta0 -s 10.98.99.2/32 -d 10.98.99.1/32 -p icmp --icmp-type echo-request -m comment --comment wmesh-third-dual-radio-6g-v1 -j DROP'
rule5='-A OUTPUT -o wmbhsta1 -s 10.99.99.2/32 -d 10.99.99.1/32 -p icmp --icmp-type echo-request -m comment --comment wmesh-third-dual-radio-5g-v1 -j DROP'
cat > "$fixture/iptables" <<'MOCK'
#!/bin/sh
set -eu
f=${DUAL_VM_FIXTURE:?}
[ "$1" = -w ] && [ "$2" = 2 ] || exit 2
shift 2
case "$*" in
'-S OUTPUT')
    echo '-P OUTPUT ACCEPT'
    [ ! -f "$f/live6" ] || cat "$f/live6"
    [ ! -f "$f/live5" ] || cat "$f/live5"
    echo '-A OUTPUT -o lo -j ACCEPT';;
'-t mangle -S') echo '-P OUTPUT ACCEPT';;
'-C OUTPUT '*)
    expected="-A OUTPUT ${*#-C OUTPUT }"
    [ -f "$f/live6" ] && [ "$(cat "$f/live6")" = "$expected" ] && exit 0
    [ -f "$f/live5" ] && [ "$(cat "$f/live5")" = "$expected" ] && exit 0
    exit 1;;
'-I OUTPUT 1 '*) printf '%s\n' "-A OUTPUT ${*#-I OUTPUT 1 }" > "$f/live6";;
'-I OUTPUT 2 '*)
    [ ! -f "$f/fail-insert5" ] || exit 1
    [ ! -f "$f/delay-insert5" ] || { : > "$f/insert5-entered"; trap '' TERM; sleep 8; }
    printf '%s\n' "-A OUTPUT ${*#-I OUTPUT 2 }" > "$f/live5";;
'-D OUTPUT '*)
    expected="-A OUTPUT ${*#-D OUTPUT }"
    if [ -f "$f/live6" ] && [ "$(cat "$f/live6")" = "$expected" ]; then rm "$f/live6"; exit 0; fi
    if [ -f "$f/live5" ] && [ "$(cat "$f/live5")" = "$expected" ]; then
        [ ! -f "$f/hang-delete5" ] || { : > "$f/delete5-entered"; trap '' TERM; while :; do sleep 1; done; }
        rm "$f/live5"; exit 0
    fi
    exit 1;;
*) exit 2;;
esac
MOCK
cat > "$fixture/sh" <<'MOCK'
#!/bin/sh
f=${DUAL_VM_FIXTURE:?}
case " $* " in
*' -I OUTPUT 2 '*)
    if [ -f "$f/pre-receipt-block" ]; then
        : > "$f/pre-receipt-entered"
        trap '' TERM
        while [ ! -f "$f/release-pre-receipt" ]; do sleep 1; done
    fi;;
esac
exec /bin/sh "$@"
MOCK
cat > "$fixture/ip" <<'MOCK'
#!/bin/sh
case "$*" in
'-4 rule show')
    [ ! -f "$DUAL_VM_FIXTURE/fail-rule4" ] || exit 2
    printf '0:\tfrom all lookup local \n'
    [ ! -f "$DUAL_VM_FIXTURE/extra-rule4" ] || printf '100:\tfrom all fwmark 0x1 lookup 100 \n'
    printf '32766:\tfrom all lookup main \n32767:\tfrom all lookup default \n';;
'-6 rule show')
    [ ! -f "$DUAL_VM_FIXTURE/fail-rule6" ] || exit 2
    printf '0:\tfrom all lookup local \n'
    [ ! -f "$DUAL_VM_FIXTURE/extra-rule6" ] || printf '100:\tfrom all fwmark 0x1 lookup 100 \n'
    printf '32766:\tfrom all lookup main \n';;
'-4 route show table all'|'-6 route show table all') :;;
*) exit 2;;
esac
MOCK
chmod 700 "$fixture/iptables" "$fixture/sh" "$fixture/ip"
uptime_s() { awk '{split($1,a,"."); print a[1]}' /proc/uptime; }
same_pid() {
    [ "$(awk '{print $22}' "/proc/$1/stat" 2>/dev/null)" = "$2" ] || return 1
    case "$(awk '{print $3}' "/proc/$1/stat" 2>/dev/null)" in Z|X|'') return 1;; esac
}
service_absent() { [ "$(ubus -S call service list '{"name":"wmesh-third-dual-radio-probe-watch"}' 2>/dev/null)" = '{}' ]; }
ready() {
    [ -f "$state/watch.ready" ] || return 1
    read -r b p s < "$state/watch.ready" || return 1
    [ "$b" = "$boot" ] && same_pid "$p" "$s" &&
    tr '\000' '\n' < "/proc/$p/environ" | grep -Fxq "DUAL_VM_FIXTURE=$fixture"
}
wait_for() { i=0; while ! "$1" && [ "$i" -lt 100 ]; do sleep 0.1; i=$((i+1)); done; "$1" || { echo "timeout_$1" >&2; exit 1; }; }
clean() { [ -f "$state/stopped" ] && [ ! -f "$state/quarantined" ] && [ ! -f "$fixture/live6" ] && [ ! -f "$fixture/live5" ]; }
quarantined() { [ -f "$state/quarantined" ] && [ ! -f "$state/stopped" ] && ready; }
pre_receipt_entered() { [ -f "$fixture/pre-receipt-entered" ] && [ ! -f "$state/insert5.pid" ]; }
delete5_entered() { [ -f "$fixture/delete5-entered" ] && [ -f "$state/delete5.pid" ]; }
reset_state() {
    [ ! -e "$state" ] || { echo state_collision >&2; exit 1; }
    mkdir -m 0700 "$state"
    printf '%s\n' "$boot" > "$state/boot"
    printf '%s\n' "$(( $(uptime_s) + 30 ))" > "$state/arm.deadline"
    printf '%s\n' "$(( $(uptime_s) + 20 ))" > "$state/deadline"
    printf '%s\n' '-P OUTPUT ACCEPT
-A OUTPUT -o lo -j ACCEPT' > "$state/output.before"
}
stop_watch() {
    "$init" stop
    wait_for service_absent
    if [ -f "$state/watch.ready" ]; then
        read -r b p s < "$state/watch.ready" || exit 1
        i=0; while same_pid "$p" "$s" && [ "$i" -lt 100 ]; do sleep 0.1; i=$((i+1)); done
        ! same_pid "$p" "$s" || { echo watcher_still_live >&2; exit 1; }
    fi
}
clear_state() {
    service_absent && clean || { echo unsafe_state_clear >&2; exit 1; }
    sleep 1
    clean || { echo late_rule >&2; exit 1; }
    rm -rf "$state"
}
cleanup() {
    [ ! -e "$init" ] || "$init" stop >/dev/null 2>&1 || :
    if [ -e "$state" ] || [ -e "$fixture/live6" ] || [ -e "$fixture/live5" ]; then
        echo "vm_fixture_retained=$stage" >&2
    else
        rm -rf "$stage"
    fi
}
trap cleanup EXIT

# Stop before any insert must not create a rule.
reset_state
"$init" start; wait_for ready
: > "$state/stop.request"
wait_for clean
stop_watch; clear_state
echo dual_vm_stop_before_start=passed

# Arm deadline must reject an injector, including the watcher stop race.
reset_state
printf '%s\n' "$(uptime_s)" > "$state/arm.deadline"
"$init" start; wait_for ready
i=0; while [ ! -f "$state/stop.request" ] && [ "$i" -lt 100 ]; do sleep 0.1; i=$((i+1)); done
[ -f "$state/stop.request" ] || { echo arm_expiry_missing >&2; exit 1; }
PATH="$fixture:$PATH" DUAL_VM_FIXTURE="$fixture" "$actor" inject >/dev/null 2>&1 &&
    { echo expired_inject_accepted >&2; exit 1; }
wait_for clean
stop_watch; clear_state
echo dual_vm_arm_expiry_rejects_inject=passed

# A failed second insertion leaves only the 6 GHz tag; watcher removes it.
# Admission checks require real T2 ownership and are deliberately not mocked
# by this VM. The exact interrupted child receipts are supplied here.
reset_state
printf '%s\n' "$rule6" > "$fixture/live6"
: > "$state/insert6.intent"; printf '999999 1\n' > "$state/insert6.pid"
: > "$state/insert5.intent"; printf '999998 1\n' > "$state/insert5.pid"
"$init" start; wait_for ready
: > "$state/stop.request"
wait_for clean
stop_watch; clear_state
echo dual_vm_partial_first_insert=passed

# Both tags, watcher SIGKILL, procd respawn, then two-tag removal.
reset_state
printf '%s\n' "$rule6" > "$fixture/live6"
printf '%s\n' "$rule5" > "$fixture/live5"
: > "$state/insert6.intent"; printf '999999 1\n' > "$state/insert6.pid"
: > "$state/insert5.intent"; printf '999998 1\n' > "$state/insert5.pid"
"$init" start; wait_for ready
read -r b oldpid oldstart < "$state/watch.ready"
kill -KILL "$oldpid"
i=0; while [ "$i" -lt 100 ]; do
    if ready; then read -r b newpid newstart < "$state/watch.ready"; [ "$newpid" != "$oldpid" ] && break; fi
    sleep 0.1; i=$((i+1))
done
[ "${newpid:-}" != "$oldpid" ] && ready || { echo procd_respawn_missing >&2; exit 1; }
: > "$state/stop.request"; wait_for clean
stop_watch; clear_state
echo dual_vm_watcher_sigkill_two_tags=passed

# A delayed second insert may not appear after terminal cleanup.
reset_state
printf '%s\n' "$rule6" > "$fixture/live6"
: > "$state/insert6.intent"; printf '999999 1\n' > "$state/insert6.pid"
"$init" start; wait_for ready
: > "$fixture/pre-receipt-block"
awk '/^spawn\(\) \{/ {copy=1} copy {print} copy && /^}/ {exit}' "$actor" > "$fixture/spawn.function"
cat > "$fixture/spawn-caller" <<'CALLER'
#!/bin/sh
set -eu
state=/tmp/run/wmesh-third-dual-radio-probe-loss
proc_start() { awk '{print $22}' "/proc/$1/stat" 2>/dev/null || :; }
num() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
live_pid() { num "$1" && num "$2" && [ "$(proc_start "$1")" = "$2" ] && kill -0 "$1" 2>/dev/null; }
receipt_pid() { read -r cp cs < "$1"; num "$cp" && num "$cs"; }
drain() { return 1; }
. "$DUAL_VM_FIXTURE/spawn.function"
spawn insert5 -I OUTPUT 2 -o wmbhsta1 -s 10.99.99.2/32 -d 10.99.99.1/32 -p icmp --icmp-type echo-request -m comment --comment wmesh-third-dual-radio-5g-v1 -j DROP
CALLER
chmod 700 "$fixture/spawn-caller"
PATH="$fixture:$PATH" DUAL_VM_FIXTURE="$fixture" "$fixture/spawn-caller" & caller=$!
wait_for pre_receipt_entered
kill -KILL "$caller" 2>/dev/null || :; wait "$caller" 2>/dev/null || :
: > "$state/stop.request"; wait_for quarantined
: > "$fixture/release-pre-receipt"
wait_for clean
sleep 2
[ ! -e "$fixture/live5" ] || { echo late_insert_after_stop >&2; exit 1; }
stop_watch; clear_state
rm -f "$fixture/pre-receipt-block" "$fixture/pre-receipt-entered" "$fixture/release-pre-receipt"
echo dual_vm_late_second_insert_drained=passed

# Hung second deletion must quarantine and retry after the child is drained.
reset_state
printf '%s\n' "$rule6" > "$fixture/live6"
printf '%s\n' "$rule5" > "$fixture/live5"
: > "$state/insert6.intent"; printf '999999 1\n' > "$state/insert6.pid"
: > "$state/insert5.intent"; printf '999998 1\n' > "$state/insert5.pid"
: > "$fixture/hang-delete5"
"$init" start; wait_for ready
: > "$state/stop.request"
wait_for delete5_entered
wait_for quarantined
rm -f "$fixture/hang-delete5"
wait_for clean
stop_watch; clear_state
echo dual_vm_hung_second_delete_retry=passed

# A policy rule outside the main table fails the extracted actor predicate.
awk '/^policy_ok\(\) \{/ {copy=1} copy {print} copy && /^}/ {exit}' "$actor" > "$fixture/policy.function"
cat > "$fixture/policy-caller" <<'CALLER'
#!/bin/sh
set -eu
. "$DUAL_VM_FIXTURE/policy.function"
policy_ok
CALLER
chmod 700 "$fixture/policy-caller"
PATH="$fixture:$PATH" DUAL_VM_FIXTURE="$fixture" "$fixture/policy-caller" ||
    { echo baseline_policy_rejected >&2; exit 1; }
for mutation in extra-rule4 extra-rule6 fail-rule4 fail-rule6; do
    : > "$fixture/$mutation"
    PATH="$fixture:$PATH" DUAL_VM_FIXTURE="$fixture" "$fixture/policy-caller" >/dev/null 2>&1 &&
        { echo "policy_mutation_accepted=$mutation" >&2; exit 1; }
    rm -f "$fixture/$mutation"
done
echo dual_vm_policy_rule_mismatch_rejected=passed
exit 0

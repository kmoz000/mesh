#!/bin/sh
# Disposable OpenWrt QEMU only. Real root procd watcher and wrapped transaction;
# candidate RTT sockets open, but no target is published and no RTT is sent.
set -eu
set +x
umask 077
guard_src=$1
init_src=$2
lockfd_src=$3
candidate_src=$4
udp_mock_src=$5
observer_src=$6
out=$7
mode=${8:-positive}
case "$mode" in positive|preexisting_regular|preexisting_symlink) :;; *) exit 2;; esac
network_dirty=0
trial=77777777777777777777777777777777
boot=$(cat /proc/sys/kernel/random/boot_id) || exit 2
stage=/tmp/wmesh-matched-service-v1-root-$trial
state=/tmp/run/wmesh-matched-service-v1-root-$trial
service=wmesh-matched-service-v1-root-$trial-watch
sentinel=/tmp/wmesh-disposable-vm-authorized
fail() { echo "rtt_pretarget_vm_error=$1" >&2; exit 1; }
num() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
owned() {
    [ -f "$1" ] && [ ! -L "$1" ] &&
        [ "$(stat -c '%u:%g:%a:%h' "$1")" = "0:0:$2:1" ]
}
pair() {
    num "$1" && [ -d "/proc/$1" ] || return 1
    row=$(cat "/proc/$1/stat") || return 1
    case "$row" in "$1 "*') '*) :;; *) return 1;; esac
    tail=${row##*) }; [ "$tail" != "$row" ] || return 1
    set -- $tail; [ "$#" -ge 20 ] || return 1
    code=$1; shift 19; num "$1" || return 1
    printf '%s %s\n' "$code" "$1"
}
live() {
    seen=$(pair "$1") || return 1
    read -r code start <<EOF
$seen
EOF
    [ "$start" = "$2" ] && { [ "$code" = R ] || [ "$code" = S ]; } &&
        kill -0 "$1" 2>/dev/null
}
gone() {
    num "$1" && num "$2" || return 1
    [ -d "/proc/$1" ] || return 0
    seen=$(pair "$1") || return 1
    read -r code start <<EOF
$seen
EOF
    [ "$start" != "$2" ] || [ "$code" = Z ] || [ "$code" = X ]
}
wait_file() {
    name=$1; path=$2; i=0
    while [ ! -f "$path" ] || [ -L "$path" ]; do
        i=$((i+1)); [ "$i" -le 12 ] || fail "$name"
        sleep 1
    done
}
observer_now() {
    stamp=$("$observer_src" now) || return 1
    case "$stamp" in mono_ns=*) stamp=${stamp#mono_ns=};; *) return 1;; esac
    num "$stamp" && printf '%s\n' "$stamp"
}
observer_bound() {
    side=$1; phase=$2; iface=$3; observer_pid=$4
    path=$out/observer.$side.$phase
    i=0
    until grep -q '^bound ' "$path" 2>/dev/null; do
        i=$((i+1)); [ "$i" -le 5 ] && kill -0 "$observer_pid" 2>/dev/null || return 1
        sleep 1
    done
    owned "$path" 600 || return 1
    IFS=' ' read -r tag ri rid rp rs rm extra < "$path" || return 1
    [ "$tag" = bound ] && [ "$ri" = "interface=$iface" ] &&
        [ -z "$extra" ] || return 1
    case "$rid" in ifindex=*) rid=${rid#ifindex=};; *) return 1;; esac
    case "$rp" in pid=*) rp=${rp#pid=};; *) return 1;; esac
    case "$rs" in start=*) rs=${rs#start=};; *) return 1;; esac
    case "$rm" in mono_ns=*) rm=${rm#mono_ns=};; *) return 1;; esac
    num "$rid" && num "$rp" && num "$rs" && num "$rm" &&
        [ "$rid" = "$(cat "/sys/class/net/$iface/ifindex")" ] &&
        [ "$rp" = "$observer_pid" ] && live "$rp" "$rs" || return 1
    printf '%s\n' "$rm" > "$out/observer.$side.$phase.bind-ns" || return 1
    sed -n '1p' "$path" > "$out/observer.$side.$phase.ready" || return 1
}
network_restore() {
    ip neigh del 10.98.99.2 dev br-lan || fail neigh6_remove
    ip neigh del 10.99.99.2 dev br-lan || fail neigh5_remove
    ip addr del 10.98.99.1/30 dev br-lan || fail addr6_remove
    ip addr del 10.99.99.1/30 dev br-lan || fail addr5_remove
    ip -4 -o addr show dev br-lan > "$out/addr.after" || fail addr_after
    ip -4 route get 192.168.1.2 from 192.168.1.1 > "$out/route.after" || fail route_after
    ip neigh show to 10.98.99.2 dev br-lan > "$out/neigh6.after" || fail neigh_after
    ip neigh show to 10.99.99.2 dev br-lan > "$out/neigh5.after" || fail neigh_after
    cmp -s "$out/addr.before" "$out/addr.after" &&
        cmp -s "$out/route.before" "$out/route.after" &&
        cmp -s "$out/neigh6.before" "$out/neigh6.after" &&
        cmp -s "$out/neigh5.before" "$out/neigh5.after" || fail network_restore
    network_dirty=0
}
network_failure_cleanup() (
    set +e
    ip neigh del 10.98.99.2 dev br-lan > "$out/cleanup.neigh6.out" 2> "$out/cleanup.neigh6.err"; n6=$?
    ip neigh del 10.99.99.2 dev br-lan > "$out/cleanup.neigh5.out" 2> "$out/cleanup.neigh5.err"; n5=$?
    ip addr del 10.98.99.1/30 dev br-lan > "$out/cleanup.addr6.out" 2> "$out/cleanup.addr6.err"; a6=$?
    ip addr del 10.99.99.1/30 dev br-lan > "$out/cleanup.addr5.out" 2> "$out/cleanup.addr5.err"; a5=$?
    ip -4 -o addr show dev br-lan > "$out/cleanup.addr.after" 2> "$out/cleanup.addr.err"; sa=$?
    ip -4 route get 192.168.1.2 from 192.168.1.1 > "$out/cleanup.route.after" 2> "$out/cleanup.route.err"; sr=$?
    ip neigh show to 10.98.99.2 dev br-lan > "$out/cleanup.neigh6.after" 2> "$out/cleanup.neigh6.show.err"; sn6=$?
    ip neigh show to 10.99.99.2 dev br-lan > "$out/cleanup.neigh5.after" 2> "$out/cleanup.neigh5.show.err"; sn5=$?
    cmp -s "$out/addr.before" "$out/cleanup.addr.after"; ea=$?
    cmp -s "$out/route.before" "$out/cleanup.route.after"; er=$?
    cmp -s "$out/neigh6.before" "$out/cleanup.neigh6.after"; en6=$?
    cmp -s "$out/neigh5.before" "$out/cleanup.neigh5.after"; en5=$?
    printf 'delete_neigh6=%s delete_neigh5=%s delete_addr6=%s delete_addr5=%s read_addr=%s read_route=%s read_neigh6=%s read_neigh5=%s equal_addr=%s equal_route=%s equal_neigh6=%s equal_neigh5=%s\n' \
        "$n6" "$n5" "$a6" "$a5" "$sa" "$sr" "$sn6" "$sn5" "$ea" "$er" "$en6" "$en5" > "$out/network.cleanup.status"
)
finish_exit() {
    rc=$1
    trap - EXIT
    raw_failure "$rc"
    if [ "$network_dirty" -eq 1 ] && [ -d "$out" ]; then
        network_failure_cleanup || :
    fi
    exit "$rc"
}
lock_snapshot() {
    role=$1; pid=$2; start=$3
    live "$pid" "$start" || return 1
    owned "$state/tx.lock" 600 && owned "$state/tx.lock.identity" 600 || return 1
    lock_stat=$(stat -c '%d:%i:%u:%g:%a:%h' "$state/tx.lock") || return 1
    state_pair=$(stat -c '%d:%i' "$state") || return 1
    lock_pair=$(stat -c '%d:%i' "$state/tx.lock") || return 1
    read -r lb ln sd si ld li < "$state/tx.lock.identity" || return 1
    [ "$(cat "$state/tx.lock.identity")" = "$boot $trial $sd $si $ld $li" ] &&
        [ "$lb" = "$boot" ] && [ "$ln" = "$trial" ] &&
        [ "$sd:$si" = "$state_pair" ] && [ "$ld:$li" = "$lock_pair" ] || return 1
    dest=$out/$role
    stat -Lc '%d:%i:%u:%g:%a:%h' "/proc/$pid/fd/9" > "$dest/fd9.stat" || return 1
    [ "$(cat "$dest/fd9.stat")" = "$lock_stat" ] || return 1
    stat -Lc '%F' "/proc/$pid/fd/9" > "$dest/fd9.type" || return 1
    case "$(cat "$dest/fd9.type")" in
        'regular file'|'regular empty file') :;;
        *) return 1;;
    esac
    readlink "/proc/$pid/fd/9" > "$dest/fd9.path" || return 1
    [ "$(cat "$dest/fd9.path")" = "$state/tx.lock" ] || return 1
    cat "/proc/$pid/fdinfo/9" > "$dest/fd9.info" || return 1
    [ "$(grep -c '^flags:' "$dest/fd9.info")" -eq 1 ] || return 1
    flags=$(awk '$1 == "flags:" { print $2 }' "$dest/fd9.info") || return 1
    case "$flags" in ''|*[!0-7]*) return 1;; esac
    [ "$((flags & 3))" -eq 2 ] || return 1
    live "$pid" "$start" || return 1
    [ "$(stat -c '%d:%i:%u:%g:%a:%h' "$state/tx.lock")" = "$lock_stat" ] || return 1
}
proc_snapshot() {
    role=$1; pid=$2; start=$3
    num "$pid" && num "$start" || return 1
    live "$pid" "$start" || return 1
    dest=$out/$role
    mkdir -m 0700 "$dest" || return 1
    cat "/proc/$pid/stat" > "$dest/stat" || return 1
    cat "/proc/$pid/cmdline" > "$dest/cmdline.bin" || return 1
    readlink "/proc/$pid/exe" > "$dest/exe.path" || return 1
    stat -Lc '%d:%i:%u:%g:%a:%h:%s' "/proc/$pid/exe" > "$dest/exe.stat" || return 1
    if [ "$role" = watcher ] || [ "$role" = transaction ]; then
        role_action=transact
        [ "$role" != watcher ] || role_action=watch
        tr '\000' '\n' < "$dest/cmdline.bin" > "$dest/argv.txt" || return 1
        [ "$(wc -l < "$dest/argv.txt")" -eq 5 ] || return 1
        [ "$(sed -n '1p' "$dest/argv.txt")" = /bin/sh ] || return 1
        fdarg=$(sed -n '2p' "$dest/argv.txt") || return 1
        case "$fdarg" in /proc/self/fd/*) :;; *) return 1;; esac
        fdnum=${fdarg##*/}; num "$fdnum" || return 1
        [ "$(sed -n '3p' "$dest/argv.txt")" = "$role_action" ] || return 1
        [ "$(sed -n '4p' "$dest/argv.txt")" = root ] &&
            [ "$(sed -n '5p' "$dest/argv.txt")" = "$trial" ] || return 1
        readlink "/proc/$pid/fd/$fdnum" > "$dest/guard-fd.path" || return 1
        stat -Lc '%d:%i:%u:%g:%a:%h:%s' "/proc/$pid/fd/$fdnum" \
            > "$dest/guard-fd.stat" || return 1
        stat -c '%d:%i:%u:%g:%a:%h:%s' "$stage/guard.sh" \
            > "$dest/guard-stage.stat" || return 1
        cmp -s "$dest/guard-fd.stat" "$dest/guard-stage.stat" || return 1
        [ "$(stat -c '%u:%g:%a:%h' "$stage/guard.sh")" = 0:0:755:1 ] || return 1
        lock_snapshot "$role" "$pid" "$start" || return 1
    else
        tr '\000' '\n' < "$dest/cmdline.bin" > "$dest/argv.txt" || return 1
        [ "$(wc -l < "$dest/argv.txt")" -eq 5 ] || return 1
        [ "$(sed -n '1p' "$dest/argv.txt")" = "$stage/t2-matched-service-icmp-rtt" ] &&
            [ "$(sed -n '2p' "$dest/argv.txt")" = probe_preopen ] &&
            [ "$(sed -n '3p' "$dest/argv.txt")" = A ] &&
            [ "$(sed -n '4p' "$dest/argv.txt")" = "$trial" ] &&
            [ "$(sed -n '5p' "$dest/argv.txt")" = "$idx" ] || return 1
        stat -c '%d:%i:%u:%g:%a:%h:%s' "$stage/t2-matched-service-icmp-rtt" \
            > "$dest/staged-candidate.stat" || return 1
        cmp -s "$dest/exe.stat" "$dest/staged-candidate.stat" || return 1
        ls -lan "/proc/$pid/fd" > "$dest/fd-list.txt" || return 1
        [ "$(grep -c 'socket:\[' "$dest/fd-list.txt")" -ge 2 ] || return 1
    fi
}
raw_failure() {
    rc=$1
    [ "$rc" -eq 0 ] && return 0
    printf 'fixture_rc=%s\n' "$rc" > "$out/failure.status" 2>/dev/null || :
    if [ -d "$state" ]; then
        ls -lan "$state" > "$out/failure.state-inventory" 2>/dev/null || :
        ubus -S call service list "{\"name\":\"$service\"}" \
            > "$out/failure.service.json" 2>/dev/null || :
    fi
}
trap 'finish_exit $?' EXIT
[ "$(id -u)" = 0 ] && grep -qi openwrt /etc/os-release &&
    owned "$sentinel" 600 &&
    [ "$(cat "$sentinel")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] &&
    [ -f /proc/device-tree/model ] &&
    grep -Eqi 'QEMU|linux,dummy-virt' /proc/device-tree/model &&
    [ ! -e /sys/class/net/eth5 ] && [ ! -e /sys/class/net/wmbhsta0 ] &&
    [ ! -e "$stage" ] && [ ! -L "$stage" ] &&
    [ ! -e "$state" ] && [ ! -L "$state" ] &&
    [ ! -e "$out" ] && [ ! -L "$out" ] || fail disposable
for f in "$guard_src" "$init_src" "$lockfd_src" "$candidate_src" \
         "$udp_mock_src" "$observer_src"; do
    owned "$f" 700 || fail source_identity
done
mkdir -m 0700 "$out" || fail output_dir
set -- /sys/class/net/br-lan/brif/*
[ "$#" -eq 1 ] && [ "$1" = /sys/class/net/br-lan/brif/eth0 ] &&
    [ "$(readlink -f /sys/class/net/eth0/master)" = "$(readlink -f /sys/class/net/br-lan)" ] ||
    fail bridge_slave_identity
ls -ldn /sys/class/net/br-lan/brif /sys/class/net/br-lan/brif/eth0 \
    > "$out/bridge-slave.stat" || fail bridge_slave_archive
ip -o link show dev eth0 > "$out/eth0.link" || fail bridge_slave_archive
ip -4 -o addr show dev br-lan > "$out/addr.before" || fail addr_before
! grep -Eq 'inet (10\.98\.99\.1|10\.99\.99\.1)/' "$out/addr.before" || fail alias_existing
ip -4 route get 192.168.1.2 from 192.168.1.1 > "$out/route.before" || fail route_before
ip neigh show to 10.98.99.2 dev br-lan > "$out/neigh6.before" || fail neigh_before
ip neigh show to 10.99.99.2 dev br-lan > "$out/neigh5.before" || fail neigh_before
[ ! -s "$out/neigh6.before" ] && [ ! -s "$out/neigh5.before" ] || fail neigh_existing
network_dirty=1
ip addr add 10.98.99.1/30 dev br-lan || fail addr6
ip addr add 10.99.99.1/30 dev br-lan || fail addr5
ip neigh replace 10.98.99.2 lladdr 02:00:00:00:98:02 dev br-lan nud permanent || fail neigh6
ip neigh replace 10.99.99.2 lladdr 02:00:00:00:99:02 dev br-lan nud permanent || fail neigh5
idx=$(cat /sys/class/net/br-lan/ifindex) || fail ifindex
num "$idx" || fail ifindex
mkdir -m 0700 "$stage" || fail stage
udp_sha=$(sha256sum "$udp_mock_src"); udp_sha=${udp_sha%% *}
rtt_sha=$(sha256sum "$candidate_src"); rtt_sha=${rtt_sha%% *}
[ "$(grep -c '^preopen_helper=\$stage/t2-matched-rtt-preopen-vm$' "$guard_src")" -eq 1 ] &&
    [ "$(grep -c ' probe_prepare ' "$guard_src")" -eq 1 ] &&
    [ "$(grep -c '^expected_sha=' "$guard_src")" -eq 1 ] &&
    [ "$(grep -c '^expected_rtt_sha=' "$guard_src")" -eq 1 ] || fail guard_source_shape
sed -e "s/^expected_sha=.*/expected_sha=$udp_sha/" \
    -e "s/^expected_rtt_sha=.*/expected_rtt_sha=$rtt_sha/" \
    -e 's|^preopen_helper=.*|preopen_helper=$stage/t2-matched-service-icmp-rtt|' \
    -e 's/ probe_prepare / probe_preopen /' \
    "$guard_src" > "$stage/guard.sh" || fail guard_render
sed "s/@TRIAL@/$trial/g" "$init_src" > "$stage/$service" || fail init_render
grep -q "probe_preopen" "$stage/guard.sh" &&
    ! grep -q 'probe_prepare' "$stage/guard.sh" &&
    ! grep -q '@TRIAL@' "$stage/$service" || fail render_shape
cp "$lockfd_src" "$stage/t2-matched-rtt-lockfd" || fail lockfd_stage
cp "$candidate_src" "$stage/t2-matched-service-icmp-rtt" || fail rtt_stage
cp "$udp_mock_src" "$stage/t2-matched-service-udp" || fail udp_stage
chmod 0755 "$stage/guard.sh" "$stage/$service" \
    "$stage/t2-matched-rtt-lockfd" "$stage/t2-matched-service-icmp-rtt" \
    "$stage/t2-matched-service-udp" || fail stage_mode
for f in guard.sh "$service" t2-matched-rtt-lockfd \
         t2-matched-service-icmp-rtt t2-matched-service-udp; do
    owned "$stage/$f" 755 || fail staged_file
done
sha256sum "$stage/guard.sh" "$stage/$service" \
    "$stage/t2-matched-rtt-lockfd" "$stage/t2-matched-service-icmp-rtt" \
    "$stage/t2-matched-service-udp" > "$out/staged.sha256" || fail staged_hash
[ "$(sha256sum "$stage/t2-matched-service-icmp-rtt" | cut -d' ' -f1)" = "$rtt_sha" ] &&
    [ "$(sha256sum "$stage/t2-matched-service-udp" | cut -d' ' -f1)" = "$udp_sha" ] || fail staged_binary_changed
if [ "$mode" != positive ]; then
    pause=/tmp/wmesh-matched-service-v1-vm-pause-before-initial
    [ ! -e "$pause" ] && [ ! -L "$pause" ] || fail pause_existing
    : > "$pause" || fail pause_create
    owned "$pause" 600 || fail pause_identity
    "$stage/guard.sh" arm root "$trial" "$boot" "$trial" "$idx" "$idx" \
        A 1924187 5197 > "$out/arm.out" 2> "$out/arm.err" & arm_pid=$!
    wait_file initial_pause "$state/initial.pause.entered"
    owned "$state/initial.pause.entered" 600 &&
        [ ! -e "$state/launch.rtt.intent" ] &&
        [ ! -L "$state/launch.rtt.intent" ] || fail preexisting_setup
    if [ "$mode" = preexisting_regular ]; then
        printf '%s %s rtt\n' "$boot" "$trial" > "$state/launch.rtt.intent" || fail intent_inject
        owned "$state/launch.rtt.intent" 600 || fail intent_identity
        cat "$state/launch.rtt.intent" > "$out/injected-intent.raw" || fail intent_archive
    else
        external=/tmp/wmesh-matched-rtt-preexisting-external-$trial
        [ ! -e "$external" ] && [ ! -L "$external" ] || fail external_existing
        ln -s "$external" "$state/launch.rtt.intent" || fail intent_inject
        [ -L "$state/launch.rtt.intent" ] && [ ! -e "$external" ] || fail intent_identity
        readlink "$state/launch.rtt.intent" > "$out/injected-intent.raw" || fail intent_archive
    fi
    ls -ldn "$state/launch.rtt.intent" > "$out/injected-intent.stat" || fail intent_archive
    rm "$pause" || fail pause_release
    if wait "$arm_pid"; then arm_rc=0; else arm_rc=$?; fi
    printf '%s\n' "$arm_rc" > "$out/arm.rc" || fail arm_rc
    wait_file stop_request "$state/stop.request"
    owned "$state/quarantine" 600 && owned "$state/stop.request" 600 || fail preexisting_quarantine
    [ ! -e "$state/child.rtt.owner" ] && [ ! -L "$state/child.rtt.owner" ] &&
        [ ! -e "$state/child.rtt.approved" ] && [ ! -L "$state/child.rtt.approved" ] &&
        [ ! -e "$state/socket.ready" ] && [ ! -L "$state/socket.ready" ] &&
        [ ! -e "$state/launch.0.intent" ] && [ ! -L "$state/launch.0.intent" ] &&
        [ ! -e "$state/launch.target" ] && [ ! -L "$state/launch.target" ] &&
        [ ! -e "$state/publish.done" ] && [ ! -L "$state/publish.done" ] &&
        [ ! -e "$state/stopped" ] && [ ! -e "$state/disarmed" ] || fail preexisting_child_or_terminal
    if [ "$mode" = preexisting_symlink ]; then
        [ ! -e "$external" ] && [ ! -L "$external" ] || fail external_changed
    fi
    ubus -S call service list "{\"name\":\"$service\"}" \
        > "$out/service.quarantine.json" || fail quarantine_service
    ls -lan "$state" > "$out/quarantine.inventory" || fail quarantine_inventory
    network_restore
    printf 'rtt_sender_pretarget_%s=passed\n' "$mode"
    exit 0
fi
"$stage/guard.sh" arm root "$trial" "$boot" "$trial" "$idx" "$idx" \
    A 1924187 5197 > "$out/arm.out" 2> "$out/arm.err" || fail arm
wait_file watch_ready "$state/watch.ready"
owned "$state/watch.ready" 600 || fail watch_ready_identity
read -r wb wn wp ws < "$state/watch.ready" || fail watch_receipt
[ "$wb" = "$boot" ] && [ "$wn" = "$trial" ] && live "$wp" "$ws" || fail watch_live
owned "$state/watch.ready" 600 &&
    [ ! -e "$state/launch.rtt.intent" ] &&
    [ ! -L "$state/launch.rtt.intent" ] || fail intent_before_watch
printf 'watch_registered=%s %s %s %s intent=absent\n' "$wb" "$wn" "$wp" "$ws" \
    > "$out/ordering.watch" || fail ordering_archive
ubus -S call service list "{\"name\":\"$service\"}" > "$out/service.active.json" || fail service_active
grep -q "\"$service\"" "$out/service.active.json" || fail service_missing
proc_snapshot watcher "$wp" "$ws" || fail watcher_proc
"$observer_src" br-lan 20 > "$out/observer.master.pretarget" \
    2> "$out/observer.master.pretarget.err" & observer_master_pid=$!
"$observer_src" eth0 20 > "$out/observer.slave.pretarget" \
    2> "$out/observer.slave.pretarget.err" & observer_slave_pid=$!
observer_bound master pretarget br-lan "$observer_master_pid" || fail observer_master_bind
observer_bound slave pretarget eth0 "$observer_slave_pid" || fail observer_slave_bind
pause=/tmp/wmesh-matched-service-v1-vm-pause-after-transact-owner
[ ! -e "$pause" ] && [ ! -L "$pause" ] || fail pause_existing
: > "$pause" || fail pause_create
owned "$pause" 600 || fail pause_identity
"$stage/t2-matched-rtt-lockfd" exec "$trial" transact \
    > "$out/transact.out" 2> "$out/transact.err" & transaction_pid=$!
wait_file transaction_owner "$state/transact.owner"
wait_file transact_paused "$state/vm.transact.owner.entered"
owned "$state/transact.owner" 600 || fail transaction_owner_identity
read -r tb tn tr tp ts < "$state/transact.owner" || fail transaction_receipt
[ "$tb" = "$boot" ] && [ "$tn" = "$trial" ] && [ "$tr" = root ] &&
    [ "$tp" = "$transaction_pid" ] && live "$tp" "$ts" || fail transaction_live
proc_snapshot transaction "$tp" "$ts" || fail transaction_proc
[ ! -e "$state/launch.rtt.intent" ] &&
    [ ! -L "$state/launch.rtt.intent" ] &&
    [ ! -e "$state/socket.ready" ] && [ ! -L "$state/socket.ready" ] || fail intent_before_owner
printf 'transact_owner=%s %s %s %s %s intent=absent socket=absent\n' \
    "$tb" "$tn" "$tr" "$tp" "$ts" > "$out/ordering.transact" || fail ordering_archive
rm "$pause" || fail pause_release
wait_file socket_ready "$state/socket.ready"
owned "$state/launch.rtt.intent" 600 &&
    [ "$(cat "$state/launch.rtt.intent")" = "$boot $trial rtt" ] || fail intent_after_owner
cat "$state/launch.rtt.intent" > "$out/ordering.rtt-intent" || fail ordering_archive
ls -ldn "$state/launch.rtt.intent" > "$out/ordering.rtt-intent.stat" || fail ordering_archive
owned "$state/socket.ready" 600 && owned "$state/child.rtt.owner" 600 || fail socket_receipts
read -r cb cn cp cs < "$state/child.rtt.owner" || fail child_receipt
[ "$cb" = "$boot" ] && [ "$cn" = "$trial" ] && live "$cp" "$cs" || fail child_live
[ "$(cat "$state/socket.ready")" = "$boot $trial $cp $cs $idx" ] || fail socket_receipt_content
proc_snapshot child "$cp" "$cs" || fail child_proc
stat -c '%d:%i:%u:%g:%a:%h' "$state/tx.lock" > "$out/lock.stat" || fail lock_stat
cat "$state/tx.lock.identity" > "$out/lock.identity" || fail lock_identity
cat "$state/socket.ready" > "$out/socket.ready" || fail socket_archive
cat "$state/child.rtt.owner" > "$out/child.rtt.owner" || fail child_archive
cat "$state/watch.ready" > "$out/watch.ready" || fail watch_archive
cat "$state/transact.owner" > "$out/transact.owner" || fail transact_archive
[ ! -e "$state/launch.target" ] && [ ! -L "$state/launch.target" ] &&
    [ ! -e "$state/publish.done" ] && [ ! -L "$state/publish.done" ] &&
    [ ! -e "$state/child.rtt.target.ready" ] &&
    [ ! -e "$state/launch.0.intent" ] || fail premature_target
socket_observed_ns=$(awk '{printf "%.0f\n", $1*1000000000}' /proc/uptime) || fail clock
num "$socket_observed_ns" || fail clock
sleep 3
if wait "$observer_master_pid"; then :; else fail observer_master_nonzero; fi
if wait "$observer_slave_pid"; then :; else fail observer_slave_nonzero; fi
for side in master slave; do
    iface=br-lan; [ "$side" != slave ] || iface=eth0
    grep -Eq "^interface=$iface icmp_source_packets=0 other_icmp=0 frames=[0-9]+ outgoing=[0-9]+ eth_ipv4=[0-9]+ ipv4=[0-9]+ icmp=[0-9]+ pinned_source=[0-9]+ vlan=[0-9]+ unsupported_l2=0 packet_stats=[0-9]+ packet_drops=0 first_ifindex=[0-9]+ first_pkttype=-?[0-9]+ first_eth=[0-9]+ start_ns=[0-9]+ end_ns=[0-9]+$" \
        "$out/observer.$side.pretarget" || fail packet_seen
    sed -n 's/.* end_ns=\([0-9][0-9]*\)$/\1/p' "$out/observer.$side.pretarget" \
        > "$out/observer.$side.end_ns" || fail observer_end
    end_ns=$(cat "$out/observer.$side.end_ns") || fail observer_end
    num "$end_ns" && [ "$end_ns" -ge "$((socket_observed_ns+3000000000))" ] || fail observer_window
done
[ ! -e "$state/launch.target" ] && [ ! -e "$state/publish.done" ] &&
    [ ! -e "$state/child.rtt.target.ready" ] &&
    live "$cp" "$cs" && live "$tp" "$ts" && live "$wp" "$ws" || fail pretarget_state
stop_invoked_ns=$(awk '{printf "%.0f\n", $1*1000000000}' /proc/uptime) || fail stop_clock
num "$stop_invoked_ns" || fail stop_clock
"$stage/t2-matched-rtt-lockfd" exec "$trial" stop \
    > "$out/stop.out" 2> "$out/stop.err" || fail stop
owned "$state/stop.request" 600 && owned "$state/stopped" 600 || fail stop_receipts
[ ! -e "$state/launch.target" ] && [ ! -L "$state/launch.target" ] &&
    [ ! -e "$state/publish.done" ] && [ ! -L "$state/publish.done" ] &&
    [ ! -e "$state/child.rtt.target.ready" ] &&
    [ ! -e "$state/launch.0.intent" ] &&
    [ ! -e "$state/child.0.owner" ] || fail stopped_without_target
if wait "$transaction_pid"; then transaction_rc=0; else transaction_rc=$?; fi
printf '%s\n' "$transaction_rc" > "$out/transaction.rc" || fail transaction_rc
gone "$tp" "$ts" && gone "$cp" "$cs" || fail stopped_child_transaction_live
"$stage/t2-matched-rtt-lockfd" exec "$trial" verify \
    > "$out/verify.out" 2> "$out/verify.err" || fail verify
"$stage/t2-matched-rtt-lockfd" exec "$trial" disarm \
    > "$out/disarm.out" 2> "$out/disarm.err" || fail disarm
owned "$state/disarmed" 600 && owned "$state/watch.pre-stop" 600 &&
    owned "$state/watch.post-stop" 600 &&
    [ "$(cat "$state/watch.pre-stop")" = "$boot $trial $wp $ws" ] &&
    [ "$(cat "$state/watch.post-stop")" = "$boot $trial $wp $ws" ] &&
    [ ! -e "$state/quarantine" ] && [ ! -L "$state/quarantine" ] &&
    gone "$wp" "$ws" || fail disarm_terminal
ubus -S call service list "{\"name\":\"$service\"}" \
    > "$out/service.terminal.json" || fail service_terminal
[ "$(cat "$out/service.terminal.json")" = '{}' ] || fail service_retained
for item in child transaction watcher; do
    case "$item" in
        child) p=$cp; s=$cs;;
        transaction) p=$tp; s=$ts;;
        watcher) p=$wp; s=$ws;;
    esac
    gone "$p" "$s" || fail terminal_proc
    [ ! -d "/proc/$p" ] || {
        cat "/proc/$p/stat" > "$out/terminal.$item.live-stat" 2>/dev/null || :
        fail terminal_pid_still_present
    }
    printf '%s %s absent\n' "$p" "$s" > "$out/terminal.$item.proc" || fail terminal_archive
done
for name in stop.request stopped disarmed watch.ready watch.pre-stop \
            watch.post-stop child.rtt.owner exit.rtt.status; do
    if [ -f "$state/$name" ] && [ ! -L "$state/$name" ]; then
        ls -ldn "$state/$name" > "$out/terminal.$name.stat" || fail terminal_stat
        cat "$state/$name" > "$out/terminal.$name" || fail terminal_receipt
    else
        printf 'absent\n' > "$out/terminal.$name.absent" || fail terminal_absent
    fi
done
printf 'stop_invoked_ns=%s socket_observed_ns=%s\n' \
    "$stop_invoked_ns" "$socket_observed_ns" > "$out/ordered-times.txt" || fail order_archive
ip -4 route get 192.168.1.2 from 10.98.99.1 > "$out/calibration.route" || fail calibration_route
grep -Eq '^192\.168\.1\.2 from 10\.98\.99\.1 dev br-lan uid 0[[:space:]]*$' \
    "$out/calibration.route" || fail calibration_route
bridge fdb show br br-lan > "$out/calibration.fdb.before" || fail calibration_fdb
ip neigh show to 192.168.1.2 dev br-lan > "$out/calibration.neigh.before" || fail calibration_neigh
"$observer_src" br-lan 10 > "$out/observer.master.calibration" \
    2> "$out/observer.master.calibration.err" & calibration_master_pid=$!
"$observer_src" eth0 10 > "$out/observer.slave.calibration" \
    2> "$out/observer.slave.calibration.err" & calibration_slave_pid=$!
observer_bound master calibration br-lan "$calibration_master_pid" || fail calibration_master_bind
observer_bound slave calibration eth0 "$calibration_slave_pid" || fail calibration_slave_bind
ping_start_ns=$(observer_now) || fail ping_clock
if ping -c 1 -W 1 -I 10.98.99.1 192.168.1.2 \
    > "$out/calibration.ping.out" 2> "$out/calibration.ping.err"; then
    ping_rc=0
else
    ping_rc=$?
fi
ping_end_ns=$(observer_now) || fail ping_clock
num "$ping_start_ns" && num "$ping_end_ns" &&
    [ "$ping_end_ns" -ge "$ping_start_ns" ] || fail ping_clock
printf 'ping_start_ns=%s ping_end_ns=%s\n' "$ping_start_ns" "$ping_end_ns" \
    > "$out/calibration.ping.bracket" || fail ping_bracket
printf '%s\n' "$ping_rc" > "$out/calibration.ping.rc" || fail calibration_ping_rc
if wait "$calibration_master_pid"; then master_rc=0; else master_rc=$?; fi
if wait "$calibration_slave_pid"; then slave_rc=0; else slave_rc=$?; fi
printf 'master=%s slave=%s\n' "$master_rc" "$slave_rc" > "$out/calibration.observer.rc" || fail calibration_rc
for side in master slave; do
    bound_ns=$(cat "$out/observer.$side.calibration.bind-ns") || fail calibration_bind
    end_ns=$(sed -n 's/.* end_ns=\([0-9][0-9]*\)$/\1/p' "$out/observer.$side.calibration") || fail calibration_end
    num "$bound_ns" && num "$end_ns" &&
        [ "$bound_ns" -le "$ping_start_ns" ] &&
        [ "$end_ns" -ge "$ping_end_ns" ] || fail calibration_window
done
bridge fdb show br br-lan > "$out/calibration.fdb.after" || fail calibration_fdb
ip neigh show to 192.168.1.2 dev br-lan > "$out/calibration.neigh.after" || fail calibration_neigh
network_restore
{ [ "$master_rc" -eq 3 ] &&
    grep -Eq '^interface=br-lan icmp_source_packets=[1-9][0-9]* ' "$out/observer.master.calibration"; } ||
{ [ "$slave_rc" -eq 3 ] &&
    grep -Eq '^interface=eth0 icmp_source_packets=[1-9][0-9]* ' "$out/observer.slave.calibration"; } ||
    fail observer_not_calibrated
printf 'rtt_sender_pretarget=passed\n'

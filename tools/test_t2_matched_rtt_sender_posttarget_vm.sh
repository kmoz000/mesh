#!/bin/sh
# Disposable OpenWrt QEMU only. Real root watcher, target publisher and
# short independently captured postpublication RTT echo window.
set -eu
set +x
umask 077
guard_src=$1
init_src=$2
lockfd_src=$3
candidate_src=$4
udp_mock_src=$5
capture_src=$6
publisher_src=$7
out=$8
mode=${9:-early_stop}
[ "$mode" = early_stop ] || exit 2
network_dirty=0
trial=88888888888888888888888888888888
boot=$(cat /proc/sys/kernel/random/boot_id) || exit 2
stage=/tmp/wmesh-matched-service-v1-root-$trial
state=/tmp/run/wmesh-matched-service-v1-root-$trial
service=wmesh-matched-service-v1-root-$trial-watch
sentinel=/tmp/wmesh-disposable-vm-authorized
fail() { echo "rtt_posttarget_vm_error=$1" >&2; exit 1; }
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
    stamp=$("$capture_src" now) || return 1
    case "$stamp" in mono_ns=*) stamp=${stamp#mono_ns=};; *) return 1;; esac
    num "$stamp" && printf '%s\n' "$stamp"
}
file_presence() {
    if [ -L "$1" ]; then printf symlink
    elif [ -e "$1" ]; then printf present
    else printf absent; fi
}
commit_timeline() (
    i=0
    while [ "$i" -lt 20 ]; do
        stamp=$(observer_now 2>/dev/null || printf unknown)
        watch_pair=$(pair "$wp" 2>/dev/null || printf unknown)
        printf 'tick=%s mono_ns=%s watcher=%s target=%s done=%s udp_intent=%s udp_owner=%s stop=%s\n' \
            "$i" "$stamp" "$watch_pair" \
            "$(file_presence "$state/launch.target")" \
            "$(file_presence "$state/publish.done")" \
            "$(file_presence "$state/launch.0.intent")" \
            "$(file_presence "$state/child.0.owner")" \
            "$(file_presence "$state/stop.request")"
        i=$((i+1)); sleep 1
    done
)
observer_bound() {
    side=$1; phase=$2; iface=$3; observer_pid=$4
    path=$out/capture.$side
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
    # Read-only, bounded identity snapshot as close to a publisher refusal
    # as this guest fixture can take it. The publisher logs /proc/locks at
    # the actual nonblocking flock refusal, if one occurred.
    for actor in watcher transaction; do
        case "$actor" in
            watcher) actor_pid=${wp:-}; actor_start=${ws:-};;
            transaction) actor_pid=${tp:-}; actor_start=${ts:-};;
        esac
        dest=$out/failure.$actor.fd9
        printf 'mono_ns=%s pid=%s start=%s\n' \
            "$(observer_now 2>/dev/null || printf unknown)" \
            "$actor_pid" "$actor_start" > "$dest.identity" 2>/dev/null || :
        if [ -n "$actor_pid" ] && [ -n "$actor_start" ] &&
           live "$actor_pid" "$actor_start"; then
            stat -Lc '%d:%i:%u:%g:%a:%h:%F' "/proc/$actor_pid/fd/9" \
                > "$dest.stat" 2>/dev/null || :
            readlink "/proc/$actor_pid/fd/9" > "$dest.path" 2>/dev/null || :
            head -c 1024 "/proc/$actor_pid/fdinfo/9" \
                > "$dest.info" 2>/dev/null || :
        fi
    done
    if [ -d "$state" ]; then
        ls -lan "$state" > "$out/failure.state-inventory" 2>/dev/null || :
        ubus -S call service list "{\"name\":\"$service\"}" \
            > "$out/failure.service.json" 2>/dev/null || :
        logread -e "$service" 2> "$out/failure.logread.err" |
            head -c 16384 > "$out/failure.logread.prefix" || :
        for entry in "$state"/vm.watch.exit.*; do
            if [ -f "$entry" ] && [ ! -L "$entry" ]; then
                name=${entry##*/}
                stat -c '%d:%i:%u:%g:%a:%h:%s' "$entry" \
                    > "$out/failure.$name.stat" 2>/dev/null || :
                head -c 256 "$entry" > "$out/failure.$name" 2>/dev/null || :
            fi
        done
        for name in launch.prepare launch.approved publish.intent \
                    launch.target publish.done child.rtt.target.ready \
                    child.rtt.owner child.0.owner watch.ready \
                    vm.publisher.bracket vm.child.0.bracket; do
            if [ -f "$state/$name" ] && [ ! -L "$state/$name" ]; then
                stat -c '%d:%i:%u:%g:%a:%h:%s' "$state/$name" \
                    > "$out/failure.$name.stat" 2>/dev/null || :
                limit=256
                [ "$name" != vm.child.0.bracket ] || limit=2048
                head -c "$limit" "$state/$name" > "$out/failure.$name" 2>/dev/null || :
            fi
        done
        for name in flow.rtt.csv flow.rtt.err flow.0.csv flow.0.err; do
            if [ -f "$state/$name" ] && [ ! -L "$state/$name" ]; then
                stat -c '%s' "$state/$name" > "$out/failure.$name.size" 2>/dev/null || :
                limit=65536
                [ "$name" != flow.rtt.err ] || limit=524288
                head -c "$limit" "$state/$name" > "$out/failure.$name.prefix" 2>/dev/null || :
            fi
        done
    fi
    for actor in timeline master slave; do
        case "$actor" in
            timeline) actor_pid=${timeline_pid:-};;
            master) actor_pid=${master_pid:-};;
            slave) actor_pid=${slave_pid:-};;
        esac
        if [ -n "$actor_pid" ]; then
            if wait "$actor_pid"; then actor_rc=0; else actor_rc=$?; fi
            printf '%s\n' "$actor_rc" > "$out/failure.$actor.rc" 2>/dev/null || :
        fi
    done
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
         "$udp_mock_src" "$capture_src" "$publisher_src"; do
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
ping -c 1 -W 1 192.168.1.2 > "$out/gateway.ping.out" 2> "$out/gateway.ping.err" || fail gateway_ping
ip neigh show to 192.168.1.2 dev br-lan > "$out/gateway.neigh" || fail gateway_neigh
gateway_mac=$(awk '$1=="192.168.1.2" {for (i=2;i<NF;i++) if ($i=="lladdr") print $(i+1)}' "$out/gateway.neigh") || fail gateway_mac
[ "$gateway_mac" = 52:55:c0:a8:01:02 ] || fail gateway_mac
bridge fdb show br br-lan > "$out/gateway.fdb" || fail gateway_fdb
grep -q "$gateway_mac dev eth0 master br-lan" "$out/gateway.fdb" || fail gateway_fdb
ip neigh replace 10.98.99.2 lladdr "$gateway_mac" dev br-lan nud permanent || fail neigh6
ip neigh replace 10.99.99.2 lladdr "$gateway_mac" dev br-lan nud permanent || fail neigh5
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
cp "$publisher_src" "$stage/t2-matched-rtt-target-publish" || fail publisher_stage
chmod 0755 "$stage/guard.sh" "$stage/$service" \
    "$stage/t2-matched-rtt-lockfd" "$stage/t2-matched-service-icmp-rtt" \
    "$stage/t2-matched-service-udp" "$stage/t2-matched-rtt-target-publish" || fail stage_mode
for f in guard.sh "$service" t2-matched-rtt-lockfd \
         t2-matched-service-icmp-rtt t2-matched-service-udp t2-matched-rtt-target-publish; do
    owned "$stage/$f" 755 || fail staged_file
done
sha256sum "$stage/guard.sh" "$stage/$service" \
    "$stage/t2-matched-rtt-lockfd" "$stage/t2-matched-service-icmp-rtt" \
    "$stage/t2-matched-service-udp" "$stage/t2-matched-rtt-target-publish" \
    > "$out/staged.sha256" || fail staged_hash
[ "$(sha256sum "$stage/t2-matched-service-icmp-rtt" | cut -d' ' -f1)" = "$rtt_sha" ] &&
    [ "$(sha256sum "$stage/t2-matched-service-udp" | cut -d' ' -f1)" = "$udp_sha" ] || fail staged_binary_changed
"$stage/guard.sh" arm root "$trial" "$boot" "$trial" "$idx" "$idx" \
    A 1924187 5197 > "$out/arm.out" 2> "$out/arm.err" || fail arm
wait_file watch_ready "$state/watch.ready"
owned "$state/watch.ready" 600 || fail watch_ready_identity
read -r wb wn wp ws < "$state/watch.ready" || fail watch_receipt
[ "$wb" = "$boot" ] && [ "$wn" = "$trial" ] && live "$wp" "$ws" &&
    [ ! -e "$state/launch.rtt.intent" ] && [ ! -L "$state/launch.rtt.intent" ] ||
    fail watch_preintent
proc_snapshot watcher "$wp" "$ws" || fail watcher_proc
ubus -S call service list "{\"name\":\"$service\"}" > "$out/service.active.json" || fail service_active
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
    [ "$tp" = "$transaction_pid" ] && live "$tp" "$ts" &&
    [ ! -e "$state/launch.rtt.intent" ] || fail transaction_preintent
proc_snapshot transaction "$tp" "$ts" || fail transaction_proc
rm "$pause" || fail pause_release
wait_file socket_ready "$state/socket.ready"
owned "$state/socket.ready" 600 && owned "$state/child.rtt.owner" 600 &&
    owned "$state/launch.rtt.intent" 600 || fail socket_receipts
read -r cb cn cp cs < "$state/child.rtt.owner" || fail child_receipt
[ "$cb" = "$boot" ] && [ "$cn" = "$trial" ] && live "$cp" "$cs" || fail child_live
[ "$(cat "$state/socket.ready")" = "$boot $trial $cp $cs $idx" ] &&
    [ "$(cat "$state/launch.rtt.intent")" = "$boot $trial rtt" ] || fail socket_content
proc_snapshot child "$cp" "$cs" || fail child_proc
cat "$state/socket.ready" > "$out/socket.ready" || fail socket_archive
cat "$state/child.rtt.owner" > "$out/child.rtt.owner" || fail child_archive
cat "$state/watch.ready" > "$out/watch.ready" || fail watch_archive
cat "$state/transact.owner" > "$out/transact.owner" || fail transact_archive
stat -c '%d:%i:%u:%g:%a:%h' "$state/tx.lock" > "$out/lock.stat" || fail lock_stat
cat "$state/tx.lock.identity" > "$out/lock.identity" || fail lock_identity
[ ! -e "$state/launch.target" ] && [ ! -L "$state/launch.target" ] &&
    [ ! -e "$state/publish.done" ] && [ ! -L "$state/publish.done" ] || fail premature_target
"$capture_src" br-lan 45 "$trial" A > "$out/capture.master" \
    2> "$out/capture.master.err" & master_pid=$!
"$capture_src" eth0 45 "$trial" A > "$out/capture.slave" \
    2> "$out/capture.slave.err" & slave_pid=$!
observer_bound master capture br-lan "$master_pid" || fail master_bind
observer_bound slave capture eth0 "$slave_pid" || fail slave_bind
"$stage/t2-matched-rtt-lockfd" exec "$trial" prepare \
    > "$out/prepare.out" 2> "$out/prepare.err" || fail prepare
owned "$state/launch.prepare" 600 || fail prepare_receipt
cat "$state/launch.prepare" > "$out/launch.prepare" || fail prepare_archive
commit_timeline > "$out/commit.timeline" 2> "$out/commit.timeline.err" & timeline_pid=$!
commit_invoked_ns=$(observer_now) || fail commit_clock
"$stage/t2-matched-rtt-lockfd" exec "$trial" commit \
    > "$out/commit.out" 2> "$out/commit.err" || fail commit
commit_return_ns=$(observer_now) || fail commit_clock
printf 'invoked_ns=%s return_ns=%s\n' "$commit_invoked_ns" "$commit_return_ns" \
    > "$out/commit.bracket" || fail commit_bracket
owned "$state/vm.publisher.bracket" 600 &&
    [ "$(stat -c '%h' "$state/vm.publisher.bracket")" = 1 ] &&
    [ "$(wc -l < "$state/vm.publisher.bracket")" -eq 2 ] ||
    fail publisher_bracket
publisher_entry_line=$(sed -n '1p' "$state/vm.publisher.bracket") || fail publisher_bracket
publisher_return_line=$(sed -n '2p' "$state/vm.publisher.bracket") || fail publisher_bracket
case "$publisher_entry_line" in entry_mono_ns=*) publisher_entry_ns=${publisher_entry_line#entry_mono_ns=};; *) fail publisher_bracket;; esac
case "$publisher_return_line" in return_mono_ns=*' rc=0') publisher_return_ns=${publisher_return_line#return_mono_ns=}; publisher_return_ns=${publisher_return_ns% rc=0};; *) fail publisher_bracket;; esac
num "$publisher_entry_ns" && num "$publisher_return_ns" &&
    [ "$commit_invoked_ns" -le "$publisher_entry_ns" ] &&
    [ "$publisher_entry_ns" -le "$publisher_return_ns" ] &&
    [ "$publisher_return_ns" -le "$commit_return_ns" ] &&
    [ "$(cat "$state/vm.publisher.bracket")" = "entry_mono_ns=$publisher_entry_ns
return_mono_ns=$publisher_return_ns rc=0" ] || fail publisher_bracket
cat "$state/vm.publisher.bracket" > "$out/publisher.bracket" || fail publisher_bracket_archive
wait_file udp_owner "$state/child.0.owner"
owned "$state/child.0.owner" 600 || fail udp_owner_identity
read -r ub un up us < "$state/child.0.owner" || fail udp_owner_shape
[ "$ub" = "$boot" ] && [ "$un" = "$trial" ] && live "$up" "$us" || fail udp_live
cat "$state/child.0.owner" > "$out/child.0.owner" || fail udp_owner_archive
live "$wp" "$ws" &&
    [ "$(cat "$state/watch.ready")" = "$(cat "$out/watch.ready")" ] ||
    fail child_lock_watcher_changed
owned "$state/vm.child.0.bracket" 600 &&
    [ "$(stat -c '%h' "$state/vm.child.0.bracket")" = 1 ] &&
    [ "$(stat -c '%s' "$state/vm.child.0.bracket")" -le 2048 ] ||
    fail child_lock_bracket_identity
awk -v watcher="$wp" '
    BEGIN { n=split("before_lock lock_acquired before_target_read before_preopen_ready preopen_ready intent_committed approved lock_released",phase," ") }
    {
        split($1,p,"="); split($2,t,"="); split($3,w,"=");
        if (NF!=3 || p[1]!="phase" || p[2]!=phase[NR] ||
            t[1]!="mono_ns" || t[2]!~/^[0-9]+$/ ||
            w[1]!="pid" || w[2]!=watcher ||
            (NR>1 && t[2]<previous)) exit 1;
        previous=t[2];
    }
    END { if (NR!=n) exit 1 }
' "$state/vm.child.0.bracket" || fail child_lock_bracket_order
cat "$state/vm.child.0.bracket" > "$out/child.0.bracket" || fail child_lock_bracket_archive
live "$wp" "$ws" &&
    [ "$(cat "$state/watch.ready")" = "$(cat "$out/watch.ready")" ] ||
    fail child_lock_watcher_changed
for name in publish.intent launch.target publish.done launch.ready child.rtt.target.ready; do
    owned "$state/$name" 600 || fail published_receipt
    cat "$state/$name" > "$out/$name" || fail published_archive
done
read -r pb pn pa pi target < "$state/launch.target" || fail target_shape
[ "$pb" = "$boot" ] && [ "$pn" = "$trial" ] && [ "$pa" = A ] &&
    [ "$pi" = "$idx" ] && num "$target" &&
    [ "$(cat "$state/launch.target")" = "$boot $trial A $idx $target" ] &&
    [ "$(cat "$state/launch.ready")" = "$boot $trial $target" ] &&
    [ "$(cat "$state/child.rtt.target.ready")" = "$boot $trial $cp $cs $idx $target" ] ||
    fail target_content
num "$target" && [ "$target" -ge "$((publisher_return_ns+10000000000))" ] ||
    fail target_lead
read -r db dn dd di dt < "$state/publish.done" || fail done_shape
[ "$db" = "$boot" ] && [ "$dn" = "$trial" ] &&
[ "$dd:$di" = "$(stat -c '%d:%i' "$state/launch.target")" ] &&
    [ "$dt" = "$target" ] &&
    [ "$(cat "$state/publish.done")" = "$boot $trial $dd $di $target" ] &&
    [ "$(cat "$state/publish.intent")" = "$boot $trial root" ] ||
    fail done_content
printf 'target=%s first_planned=%s last_planned=%s\n' "$target" \
    "$((target-10000000000))" "$((target+19950000000))" > "$out/schedule.txt" || fail schedule
# The capture is line-buffered by the actor. Require several independent
# echo records before the same-lock STOP, without claiming a 600-epoch trial.
i=0
until [ "$(grep -c '^echo ' "$out/capture.master" || :)" -ge 5 ] &&
      [ "$(grep -c '^echo ' "$out/capture.slave" || :)" -ge 5 ]; do
    i=$((i+1)); [ "$i" -le 10 ] && live "$cp" "$cs" || fail early_echo_missing
    sleep 1
done
stop_invoked_ns=$(observer_now) || fail stop_clock
"$stage/t2-matched-rtt-lockfd" exec "$trial" stop \
    > "$out/stop.out" 2> "$out/stop.err" || fail stop
stop_return_ns=$(observer_now) || fail stop_clock
printf 'stop_invoked_ns=%s stop_return_ns=%s\n' "$stop_invoked_ns" "$stop_return_ns" \
    > "$out/stop.bracket" || fail stop_bracket
owned "$state/stop.request" 600 && owned "$state/stopped" 600 || fail stop_receipts
if wait "$transaction_pid"; then transaction_rc=0; else transaction_rc=$?; fi
printf '%s\n' "$transaction_rc" > "$out/transaction.rc" || fail transaction_rc
[ "$transaction_rc" -ne 0 ] &&
    [ ! -e "$state/transact.receipt" ] && [ ! -L "$state/transact.receipt" ] ||
    fail false_full_completion
gone "$tp" "$ts" && gone "$cp" "$cs" && gone "$up" "$us" ||
    fail stopped_child_transaction_live
"$stage/t2-matched-rtt-lockfd" exec "$trial" verify \
    > "$out/verify.out" 2> "$out/verify.err" || fail verify
"$stage/t2-matched-rtt-lockfd" exec "$trial" disarm \
    > "$out/disarm.out" 2> "$out/disarm.err" || fail disarm
owned "$state/disarmed" 600 && [ ! -e "$state/quarantine" ] &&
    [ ! -L "$state/quarantine" ] && gone "$wp" "$ws" || fail disarm_terminal
ubus -S call service list "{\"name\":\"$service\"}" \
    > "$out/service.terminal.json" || fail service_terminal
[ "$(cat "$out/service.terminal.json")" = '{}' ] || fail service_retained
for item in child udp transaction watcher; do
    case "$item" in child) p=$cp; s=$cs;; udp) p=$up; s=$us;; transaction) p=$tp; s=$ts;; watcher) p=$wp; s=$ws;; esac
    gone "$p" "$s" && [ ! -d "/proc/$p" ] || fail terminal_proc
    printf '%s %s absent\n' "$p" "$s" > "$out/terminal.$item.proc" || fail terminal_archive
done
if wait "$master_pid"; then master_rc=0; else master_rc=$?; fi
if wait "$slave_pid"; then slave_rc=0; else slave_rc=$?; fi
printf 'master=%s slave=%s\n' "$master_rc" "$slave_rc" > "$out/capture.rc" || fail capture_rc
[ "$master_rc" -eq 0 ] && [ "$slave_rc" -eq 0 ] || fail capture_unqualified
for side in master slave; do
    summary=$(grep '^summary ' "$out/capture.$side") || fail capture_summary
    printf '%s\n' "$summary" | grep -q ' other_icmp=0 ' &&
        printf '%s\n' "$summary" | grep -q ' invalid_echo=0 ' &&
        printf '%s\n' "$summary" | grep -q ' unsupported_l2=0 ' &&
        printf '%s\n' "$summary" | grep -q ' packet_drops=0 ' || fail capture_loss
    end_ns=$(printf '%s\n' "$summary" | sed -n 's/.* end_ns=\([0-9][0-9]*\)$/\1/p') || fail capture_end
    num "$end_ns" && [ "$end_ns" -ge "$((stop_return_ns+2000000000))" ] || fail capture_after_stop
    awk -v stop="$stop_return_ns" '$1=="echo" {split($3,a,"="); if (a[2]>stop) exit 1}' "$out/capture.$side" || fail late_echo
    awk -v start="$publisher_return_ns" '$1=="echo" {split($3,a,"="); if (a[2]<start) exit 1}' "$out/capture.$side" || fail premature_echo
    awk -v first="$((target-10000000000))" '$1=="echo" {split($3,a,"="); if (a[2]<first) exit 1}' "$out/capture.$side" || fail before_first_planned
    [ "$(grep -c '^echo ' "$out/capture.$side")" -ge 5 ] || fail capture_too_short
done
[ "$(grep -c '^echo ' "$out/capture.master")" = \
  "$(grep -c '^echo ' "$out/capture.slave")" ] || fail capture_path_mismatch
for side in master slave; do
    iface=br-lan; [ "$side" = master ] || iface=eth0
    awk -v trial="$trial" -v iface="$iface" '
        $1=="echo" {
            split($3,t,"="); split($4,e,"="); split($5,b,"=");
            split($6,id,"="); split($7,src,"="); split($8,dst,"=");
            split($9,n,"=");
            if ($2!="interface=" iface || $4!="epoch=" count || $5!="band=6" ||
                $7!="source=10.98.99.1" ||
                $8!="destination=10.98.99.2" ||
                $9!="nonce=" trial || t[1]!="mono_ns" ||
                t[2]!~/^[0-9]+$/ || t[2]<=last ||
                id[1]!="id" || id[2]!~/^[0-9]+$/) exit 1;
            print $4,$5,$6,$7,$8,$9;
            printf "%.0f\n",t[2];
            last=t[2]; count++;
        }
        END {if(count<5 || count>=600) exit 1}
    ' "$out/capture.$side" > "$out/capture.$side.mixed" || fail capture_sequence
    awk 'NR%2==1' "$out/capture.$side.mixed" > "$out/capture.$side.records" || fail capture_records
    awk 'NR%2==0' "$out/capture.$side.mixed" > "$out/capture.$side.times" || fail capture_times
done
cmp -s "$out/capture.master.records" "$out/capture.slave.records" ||
    fail capture_record_mismatch
paste "$out/capture.master.times" "$out/capture.slave.times" |
    awk '{d=$1-$2; if(d<0)d=-d; if(d>500000000)exit 1;
          printf "epoch=%d master_ns=%.0f slave_ns=%.0f delta_ns=%.0f\n",NR-1,$1,$2,d;
          count++} END {if(count<5)exit 1}' \
    > "$out/capture.cross-path" || fail capture_timestamp_mismatch
for name in flow.rtt.csv flow.rtt.err flow.0.csv flow.0.err; do
    owned "$state/$name" 600 || fail flow_output_identity
    cp "$state/$name" "$out/$name" || fail flow_output_archive
done
owned "$state/exit.rtt.status" 600 &&
    [ "$(cat "$state/exit.rtt.status")" != 0 ] &&
    [ "$(grep -c '^icmp_rtt_summary ' "$out/flow.rtt.err")" -eq 1 ] ||
    fail rtt_short_stop_status
sent=$(sed -n 's/^icmp_rtt_summary .* sent=\([0-9][0-9]*\) .*/\1/p' "$out/flow.rtt.err") ||
    fail rtt_sent_count
num "$sent" && [ "$sent" -ge 5 ] && [ "$sent" -lt 600 ] &&
    [ "$sent" = "$(grep -c '^echo ' "$out/capture.master")" ] ||
    fail rtt_capture_count
for name in stop.request stopped disarmed watch.ready watch.pre-stop watch.post-stop \
            child.rtt.owner exit.rtt.status child.0.owner exit.0.status; do
    [ ! -L "$state/$name" ] || fail terminal_symlink
    if [ -f "$state/$name" ] && [ ! -L "$state/$name" ]; then
        owned "$state/$name" 600 || fail terminal_identity
        ls -ldn "$state/$name" > "$out/terminal.$name.stat" || fail terminal_stat
        cat "$state/$name" > "$out/terminal.$name" || fail terminal_receipt
    else
        printf 'absent\n' > "$out/terminal.$name.absent" || fail terminal_absent
    fi
done
network_restore
printf 'rtt_sender_posttarget_early_stop=passed\n'

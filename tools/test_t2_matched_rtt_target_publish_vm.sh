#!/bin/sh
# One case per fresh disposable OpenWrt/QEMU guest. No payload or network writes.
set -eu
umask 077
bin=$1
out=$2
mode=$3
nonce=88888888888888888888888888888888
state=/tmp/run/wmesh-matched-service-v1-root-$nonce
marker=/tmp/wmesh-rtt-preopen-vm-$mode-$nonce
boot=$(cat /proc/sys/kernel/random/boot_id) || exit 2
idx=$(cat /sys/class/net/br-lan/ifindex) || exit 2
txn_pid=; txn_start=; child_pid=; child_start=; watch_pid=; watch_start=; pub_pid=; pub_start=
fail() { echo "publish_vm_error=$1" >&2; exit 1; }
num() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
proc_pair() {
    num "$1" && [ -d "/proc/$1" ] || return 1
    line=$(cat "/proc/$1/stat") || return 1
    case "$line" in "$1 "*') '*) :;; *) return 1;; esac
    tail=${line##*) }; [ "$tail" != "$line" ] || return 1
    set -- $tail; [ "$#" -ge 20 ] || return 1
    code=$1; shift 19; num "$1" || return 1
    printf '%s %s\n' "$code" "$1"
}
live() {
    pair=$(proc_pair "$1") || return 1
    read -r code start <<PAIR
$pair
PAIR
    [ "$start" = "$2" ] && { [ "$code" = R ] || [ "$code" = S ]; } &&
        kill -0 "$1" 2>/dev/null
}
gone() {
    [ -d "/proc/$1" ] || return 0
    pair=$(proc_pair "$1") || return 1
    read -r code start <<PAIR
$pair
PAIR
    [ "$start" != "$2" ] || [ "$code" = Z ] || [ "$code" = X ]
}
exact_start() {
    pair=$(proc_pair "$1") || return 1
    read -r code start <<PAIR
$pair
PAIR
    { [ "$code" = R ] || [ "$code" = S ]; } && printf '%s\n' "$start"
}
stop_one() {
    [ -n "$1" ] || return 0
    if live "$1" "$2"; then kill -TERM "$1" || return 1; fi
    i=0
    until gone "$1" "$2"; do
        i=$((i+1)); [ "$i" -le 5 ] || return 1
        sleep 1
    done
}
cleanup() {
    rc=$1
    set +e
    [ -z "$pub_pid" ] || { stop_one "$pub_pid" "$pub_start" || rc=1; }
    [ -z "$child_pid" ] || { stop_one "$child_pid" "$child_start" || rc=1; }
    [ -z "$txn_pid" ] || { stop_one "$txn_pid" "$txn_start" || rc=1; }
    [ -z "$watch_pid" ] || { stop_one "$watch_pid" "$watch_start" || rc=1; }
    [ -d "$state" ] && ls -la "$state" > "$out/state-final.ls" 2>&1
    [ "$(ip -4 -o addr show dev br-lan)" = "$before_addr" ] || rc=1
    [ "$(ip -4 route get 192.168.1.2 from 192.168.1.1)" = "$before_route" ] || rc=1
    exit "$rc"
}
[ "$(id -u)" = 0 ] && grep -qi openwrt /etc/os-release &&
    [ -f /tmp/wmesh-disposable-vm-authorized ] &&
    [ "$(cat /tmp/wmesh-disposable-vm-authorized)" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] &&
    [ ! -e /sys/class/net/eth5 ] && [ ! -e /sys/class/net/wmbhsta0 ] &&
    [ -f "$bin" ] && [ ! -L "$bin" ] &&
    [ "$(stat -c '%u:%a:%h' "$bin")" = 0:700:1 ] &&
    [ ! -e "$out" ] && [ ! -L "$out" ] &&
    [ ! -e "$state" ] && [ ! -L "$state" ] || fail disposable_preflight
mkdir -m 0700 "$out" || fail output
before_addr=$(ip -4 -o addr show dev br-lan) || fail network_before
before_route=$(ip -4 route get 192.168.1.2 from 192.168.1.1) || fail network_before
printf '%s\n' "$before_addr" > "$out/addr.before"
printf '%s\n' "$before_route" > "$out/route.before"
trap 'cleanup $?' EXIT
mkdir -m 0700 "$state" || fail state
printf '%s\n' "$boot" > "$state/boot"
printf '%s\n' "$nonce" > "$state/nonce"
printf 'root\n' > "$state/role"
printf 'A\n' > "$state/arm"
printf '%s\n' "$idx" > "$state/ifindex.6"
: > "$state/active"
: > "$state/tx.lock"
now=$($bin clock) || fail clock
num "$now" || fail clock
printf '%s\n' "$((now / 1000000000 + 100))" > "$state/deadline"
sleep 90 & txn_pid=$!
sleep 90 & child_pid=$!
sleep 90 & watch_pid=$!
txn_start=$(exact_start "$txn_pid") || fail txn_start
child_start=$(exact_start "$child_pid") || fail child_start
watch_start=$(exact_start "$watch_pid") || fail watch_start
printf '%s %s root %s %s\n' "$boot" "$nonce" "$txn_pid" "$txn_start" > "$state/transact.owner"
printf '%s %s %s %s\n' "$boot" "$nonce" "$child_pid" "$child_start" > "$state/child.rtt.owner"
cp "$state/child.rtt.owner" "$state/child.rtt.approved"
printf '%s %s %s %s %s\n' "$boot" "$nonce" "$child_pid" "$child_start" "$idx" > "$state/socket.ready"
printf '%s %s %s %s\n' "$boot" "$nonce" "$watch_pid" "$watch_start" > "$state/watch.ready"
dev=$(stat -c '%d' "$state") || fail dev
ino=$(stat -c '%i' "$state") || fail ino
lock_dev=$(stat -c '%d' "$state/tx.lock") || fail lockdev
lock_ino=$(stat -c '%i' "$state/tx.lock") || fail lockino
for n in "$dev" "$ino" "$lock_dev" "$lock_ino"; do num "$n" || fail identity; done
prepare_lease() {
    clock=$($bin clock) || fail prepare_clock
    printf '%s %s root %s %s\n' "$boot" "$nonce" "$clock" "$((clock+6000000000))" > "$state/launch.prepare"
    printf '%s %s\n' "$boot" "$nonce" > "$state/launch.approved"
}
run_foreground() {
    prepare_lease
    "$bin" publish "$nonce" "$idx" "$dev" "$ino" "$lock_dev" "$lock_ino" \
        > "$out/publish.out" 2> "$out/publish.err"
}
start_pub() {
    prepare_lease
    "$bin" publish "$nonce" "$idx" "$dev" "$ino" "$lock_dev" "$lock_ino" \
        > "$out/publish.out" 2> "$out/publish.err" &
    pub_pid=$!; pub_start=$(exact_start "$pub_pid") || fail pub_start
}
wait_entered() {
    i=0
    until [ -f "$state/vm.pause.$1.entered" ] &&
          [ ! -L "$state/vm.pause.$1.entered" ]; do
        i=$((i+1)); [ "$i" -le 8 ] || fail pause_missing
        sleep 1
    done
    live "$pub_pid" "$pub_start" || fail pub_changed
}
repeat_refused() {
    if "$bin" publish "$nonce" "$idx" "$dev" "$ino" "$lock_dev" "$lock_ino" \
        > "$out/repeat.out" 2> "$out/repeat.err"; then fail replay; else
        repeat_rc=$?
    fi
    printf '%s\n' "$repeat_rc" > "$out/repeat.rc"
    [ "$repeat_rc" -eq 2 ] || fail repeat_rc
    [ -f "$state/publish.intent" ] || [ -L "$state/publish.intent" ] || fail claim_missing
}
case "$mode" in
normal)
    run_foreground || fail normal_publish
    [ -f "$state/launch.target" ] && [ ! -L "$state/launch.target" ] &&
        [ "$(stat -c '%u:%a:%h' "$state/launch.target")" = 0:600:1 ] || fail normal_target
    read -r tb tn ta ti tt < "$state/launch.target" || fail normal_target_read
    [ "$tb" = "$boot" ] && [ "$tn" = "$nonce" ] && [ "$ta" = A ] &&
        [ "$ti" = "$idx" ] && num "$tt" &&
        [ "$(cat "$state/launch.target")" = "$tb $tn $ta $ti $tt" ] || fail normal_target_shape
    repeat_refused;;
partial-claim)
    printf 'armed\n' > "$marker"
    [ -f "$marker" ] && [ ! -L "$marker" ] &&
        [ "$(stat -c '%u:%g:%a:%h' "$marker")" = 0:0:600:1 ] &&
        [ "$(cat "$marker")" = armed ] || fail partial_marker
    if run_foreground; then fail injected_passed; else publish_rc=$?; fi
    printf '%s\n' "$publish_rc" > "$out/publish.rc"
    [ "$publish_rc" -eq 2 ] || fail partial_rc
    [ -f "$state/publish.intent" ] && [ ! -L "$state/publish.intent" ] &&
        [ "$(stat -c '%u:%g:%a:%h:%s' "$state/publish.intent")" = 0:0:600:1:37 ] || fail partial_claim_identity
    printf '%s ' "$boot" > "$out/claim.expected"
    cmp -s "$out/claim.expected" "$state/publish.intent" || fail partial_claim_bytes
    [ ! -e "$state/launch.target" ] && [ ! -L "$state/launch.target" ] || fail partial_target
    for candidate in "$state"/launch.target.tmp.*; do
        [ ! -e "$candidate" ] && [ ! -L "$candidate" ] || fail partial_temp
    done
    read -r pb pn pr prepared expiry < "$state/launch.prepare" || fail partial_prepare_read
    [ "$pb" = "$boot" ] && [ "$pn" = "$nonce" ] && [ "$pr" = root ] &&
        num "$prepared" && num "$expiry" &&
        [ "$expiry" -eq "$((prepared+6000000000))" ] &&
        [ "$(cat "$state/launch.prepare")" = "$pb $pn $pr $prepared $expiry" ] || fail partial_prepare_shape
    checked_now=$($bin clock) || fail partial_clock
    num "$checked_now" && [ "$checked_now" -lt "$expiry" ] || fail partial_late
    printf '%s %s %s\n' "$prepared" "$expiry" "$checked_now" > "$out/admission.ns"
    cp "$state/publish.intent" "$out/publish.intent" || fail partial_archive
    stat -c '%u:%g:%a:%h:%s:%d:%i' "$state/publish.intent" > "$out/publish.intent.stat" || fail partial_stat
    sha256sum "$state/publish.intent" > "$out/publish.intent.sha256" || fail partial_sha
    repeat_refused
    [ ! -e "$state/launch.target" ] && [ ! -L "$state/launch.target" ] || fail partial_target_after_repeat;;
fail-post-link)
    printf 'armed\n' > "$marker"
    [ -f "$marker" ] && [ ! -L "$marker" ] &&
        [ "$(stat -c '%u:%g:%a:%h' "$marker")" = 0:0:600:1 ] &&
        [ "$(cat "$marker")" = armed ] || fail postlink_marker
    if run_foreground; then fail postlink_false_success; else publish_rc=$?; fi
    printf '%s\n' "$publish_rc" > "$out/publish.rc"
    [ "$publish_rc" -eq 2 ] || fail postlink_rc
    [ -f "$state/publish.intent" ] && [ ! -L "$state/publish.intent" ] &&
        [ "$(stat -c '%u:%g:%a:%h' "$state/publish.intent")" = 0:0:600:1 ] &&
        [ "$(cat "$state/publish.intent")" = "$boot $nonce root" ] || fail postlink_claim
    [ -f "$state/launch.target" ] && [ ! -L "$state/launch.target" ] || fail postlink_target
    read -r tb tn ta ti tt < "$state/launch.target" || fail postlink_target_read
    [ "$tb" = "$boot" ] && [ "$tn" = "$nonce" ] && [ "$ta" = A ] &&
        [ "$ti" = "$idx" ] && num "$tt" &&
        [ "$(cat "$state/launch.target")" = "$tb $tn $ta $ti $tt" ] || fail postlink_target_shape
    read -r pb pn pr prepared expiry < "$state/launch.prepare" || fail postlink_prepare_read
    [ "$pb" = "$boot" ] && [ "$pn" = "$nonce" ] && [ "$pr" = root ] &&
        num "$prepared" && num "$expiry" &&
        [ "$expiry" -eq "$((prepared+6000000000))" ] &&
        [ "$(cat "$state/launch.prepare")" = "$pb $pn $pr $prepared $expiry" ] || fail postlink_prepare_shape
    checked_now=$($bin clock) || fail postlink_clock
    num "$checked_now" && [ "$checked_now" -lt "$expiry" ] &&
        [ "$((tt-checked_now))" -ge 11000000000 ] || fail postlink_late
    printf '%s %s %s %s %s\n' "$prepared" "$expiry" "$checked_now" "$tt" "$((tt-checked_now))" > "$out/admission.ns"
    found=0
    for candidate in "$state"/launch.target.tmp.*; do
        [ -e "$candidate" ] || [ -L "$candidate" ] || continue
        found=$((found+1)); tmp=$candidate
    done
    [ "$found" -eq 1 ] && [ -f "$tmp" ] && [ ! -L "$tmp" ] || fail postlink_temp
    target_stat=$(stat -c '%u:%g:%a:%h:%s:%d:%i' "$state/launch.target") || fail postlink_target_stat
    case "$target_stat" in 0:0:600:2:86:*) :;; *) fail postlink_target_identity;; esac
    [ "$target_stat" = "$(stat -c '%u:%g:%a:%h:%s:%d:%i' "$tmp")" ] &&
        cmp -s "$state/launch.target" "$tmp" || fail postlink_hardlink
    [ ! -e "$state/complete" ] && [ ! -L "$state/complete" ] || fail postlink_false_complete
    cp "$state/publish.intent" "$out/publish.intent" || fail postlink_claim_archive
    cp "$state/launch.target" "$out/launch.target" || fail postlink_target_archive
    cp "$tmp" "$out/launch.target.tmp" || fail postlink_temp_archive
    stat -c '%u:%g:%a:%h:%s:%d:%i' "$state/publish.intent" > "$out/publish.intent.stat" || fail postlink_claim_stat
    printf '%s\n' "$target_stat" > "$out/launch.target.stat"
    stat -c '%u:%g:%a:%h:%s:%d:%i' "$tmp" > "$out/launch.target.tmp.stat" || fail postlink_temp_stat
    sha256sum "$state/publish.intent" "$state/launch.target" "$tmp" > "$out/state.sha256" || fail postlink_sha
    repeat_refused;;
after-claim|after-temp)
    printf 'armed\n' > "$marker"
    start_pub
    wait_entered "$mode"
    [ -f "$state/publish.intent" ] && [ ! -L "$state/publish.intent" ] &&
        [ "$(stat -c '%u:%g:%a:%h' "$state/publish.intent")" = 0:0:600:1 ] &&
        [ "$(cat "$state/publish.intent")" = "$boot $nonce root" ] || fail claim_before_kill
    [ ! -e "$state/launch.target" ] && [ ! -L "$state/launch.target" ] || fail target_before_kill
    if [ "$mode" = after-claim ]; then
        for tmp in "$state"/launch.target.tmp.*; do
            [ ! -e "$tmp" ] && [ ! -L "$tmp" ] || fail temp_before_kill
        done
    else
        tmp="$state/launch.target.tmp.$pub_pid"
        [ -f "$tmp" ] && [ ! -L "$tmp" ] &&
            [ "$(stat -c '%u:%g:%a:%h' "$tmp")" = 0:0:600:1 ] || fail temp_before_kill
        read -r tb tn ta ti tt < "$tmp" || fail temp_read
        [ "$tb" = "$boot" ] && [ "$tn" = "$nonce" ] && [ "$ta" = A ] &&
            [ "$ti" = "$idx" ] && num "$tt" &&
            [ "$(cat "$tmp")" = "$tb $tn $ta $ti $tt" ] || fail temp_shape
    fi
    printf '%s %s\n' "$pub_pid" "$pub_start" > "$out/publisher.pidstart"
    live "$pub_pid" "$pub_start" || fail pub_changed_before_kill
    kill -KILL "$pub_pid" || fail pub_kill
    wait "$pub_pid" 2>/dev/null || :
    gone "$pub_pid" "$pub_start" || fail pub_not_gone
    pub_pid=
    rm "$marker" || fail pause_release
    [ ! -e "$state/launch.target" ] && [ ! -L "$state/launch.target" ] || fail crash_target
    cp "$state/publish.intent" "$out/publish.intent" || fail claim_archive
    stat -c '%u:%g:%a:%h:%s' "$state/publish.intent" > "$out/publish.intent.stat" || fail claim_stat
    sha256sum "$state/publish.intent" > "$out/publish.intent.sha256" || fail claim_sha
    if [ "$mode" = after-temp ]; then
        cp "$tmp" "$out/launch.target.tmp" || fail temp_archive
        stat -c '%u:%g:%a:%h:%s' "$tmp" > "$out/launch.target.tmp.stat" || fail temp_stat
        sha256sum "$tmp" > "$out/launch.target.tmp.sha256" || fail temp_sha
    fi
    repeat_refused;;
expire)
    marker=/tmp/wmesh-rtt-preopen-vm-after-temp-$nonce
    printf 'armed\n' > "$marker"
    start_pub
    wait_entered after-temp
    [ -f "$state/publish.intent" ] && [ ! -L "$state/publish.intent" ] &&
        [ "$(stat -c '%u:%g:%a:%h' "$state/publish.intent")" = 0:0:600:1 ] &&
        [ "$(cat "$state/publish.intent")" = "$boot $nonce root" ] || fail expiry_claim
    tmp="$state/launch.target.tmp.$pub_pid"
    [ -f "$tmp" ] && [ ! -L "$tmp" ] &&
        [ "$(stat -c '%u:%g:%a:%h' "$tmp")" = 0:0:600:1 ] || fail expiry_temp
    read -r tb tn ta ti tt < "$tmp" || fail expiry_temp_read
    [ "$tb" = "$boot" ] && [ "$tn" = "$nonce" ] && [ "$ta" = A ] &&
        [ "$ti" = "$idx" ] && num "$tt" &&
        [ "$(cat "$tmp")" = "$tb $tn $ta $ti $tt" ] || fail expiry_temp_shape
    [ ! -e "$state/launch.target" ] && [ ! -L "$state/launch.target" ] || fail expiry_early_target
    read -r pb pn pr prepared expiry < "$state/launch.prepare" || fail expiry_prepare_read
    [ "$pb" = "$boot" ] && [ "$pn" = "$nonce" ] && [ "$pr" = root ] &&
        num "$prepared" && num "$expiry" &&
        [ "$expiry" -eq "$((prepared+6000000000))" ] &&
        [ "$(cat "$state/launch.prepare")" = "$pb $pn $pr $prepared $expiry" ] || fail expiry_prepare_shape
    before_expiry=$($bin clock) || fail expiry_clock_before
    num "$before_expiry" && [ "$before_expiry" -lt "$expiry" ] || fail expiry_already_elapsed
    printf '%s %s\n' "$pub_pid" "$pub_start" > "$out/publisher.pidstart"
    sleep 7
    after_expiry=$($bin clock) || fail expiry_clock_after
    num "$after_expiry" && [ "$after_expiry" -gt "$expiry" ] || fail expiry_not_elapsed
    printf '%s %s %s %s\n' "$prepared" "$expiry" "$before_expiry" "$after_expiry" > "$out/lease.ns"
    live "$pub_pid" "$pub_start" || fail pub_changed_before_release
    rm "$marker" || fail pause_release
    if wait "$pub_pid"; then fail expiry_passed; else publish_rc=$?; fi
    printf '%s\n' "$publish_rc" > "$out/publish.rc"
    [ "$publish_rc" -eq 2 ] || fail expiry_rc
    gone "$pub_pid" "$pub_start" || fail pub_not_gone
    pub_pid=
    [ ! -e "$state/launch.target" ] && [ ! -L "$state/launch.target" ] || fail expiry_target
    cp "$state/publish.intent" "$out/publish.intent" || fail claim_archive
    stat -c '%u:%g:%a:%h:%s' "$state/publish.intent" > "$out/publish.intent.stat" || fail claim_stat
    sha256sum "$state/publish.intent" > "$out/publish.intent.sha256" || fail claim_sha
    cp "$tmp" "$out/launch.target.tmp" || fail temp_archive
    stat -c '%u:%g:%a:%h:%s' "$tmp" > "$out/launch.target.tmp.stat" || fail temp_stat
    sha256sum "$tmp" > "$out/launch.target.tmp.sha256" || fail temp_sha
    repeat_refused;;
replace|symlink|broken-symlink)
    marker=/tmp/wmesh-rtt-preopen-vm-after-temp-$nonce
    printf 'armed\n' > "$marker"
    start_pub
    wait_entered after-temp
    [ -f "$state/publish.intent" ] && [ ! -L "$state/publish.intent" ] &&
        [ "$(stat -c '%u:%g:%a:%h' "$state/publish.intent")" = 0:0:600:1 ] &&
        [ "$(cat "$state/publish.intent")" = "$boot $nonce root" ] || fail claim_prior
    oldpair=$(stat -c '%d:%i' "$state/publish.intent") || fail claim_ino
    cp "$state/publish.intent" "$out/claim.original" || fail claim_copy
    sha256sum "$out/claim.original" > "$out/claim.original.sha256" || fail claim_sha
    [ ! -e "$state/launch.target" ] && [ ! -L "$state/launch.target" ] || fail target_prior
    tmp="$state/launch.target.tmp.$pub_pid"
    [ -f "$tmp" ] && [ ! -L "$tmp" ] &&
        [ "$(stat -c '%u:%g:%a:%h' "$tmp")" = 0:0:600:1 ] || fail temp_prior
    read -r tb tn ta ti tt < "$tmp" || fail temp_read
    [ "$tb" = "$boot" ] && [ "$tn" = "$nonce" ] && [ "$ta" = A ] &&
        [ "$ti" = "$idx" ] && num "$tt" &&
        [ "$(cat "$tmp")" = "$tb $tn $ta $ti $tt" ] || fail temp_shape
    if [ "$mode" = replace ]; then
        cp "$out/claim.original" "$state/publish.intent.replacement" || fail claim_replace
        newpair=$(stat -c '%d:%i' "$state/publish.intent.replacement") || fail claim_new_ino
        [ "$newpair" != "$oldpair" ] &&
            [ "$(stat -c '%u:%g:%a:%h' "$state/publish.intent.replacement")" = 0:0:600:1 ] &&
            cmp -s "$out/claim.original" "$state/publish.intent.replacement" || fail claim_new_identity
        mv -f "$state/publish.intent.replacement" "$state/publish.intent" || fail claim_replace
        [ "$(stat -c '%d:%i' "$state/publish.intent")" = "$newpair" ] &&
            cmp -s "$out/claim.original" "$state/publish.intent" || fail claim_replacement_identity
        printf 'old=%s new=%s\n' "$oldpair" "$newpair" > "$out/claim.inodes"
        printf '%s %s\n' "$pub_pid" "$pub_start" > "$out/publisher.pidstart"
    else
        printf 'external_sentinel\n' > "$out/external"
        before=$(sha256sum "$out/external") || fail sentinel_hash
        before_stat=$(stat -c '%d:%i:%u:%g:%a:%h:%s' "$out/external") || fail sentinel_stat
        [ "$(stat -c '%u:%g:%a:%h' "$out/external")" = 0:0:600:1 ] || fail sentinel_identity
        external_path=$out/external
        if [ "$mode" = broken-symlink ]; then
            external_path=$out/external_absent
            [ ! -e "$external_path" ] && [ ! -L "$external_path" ] || fail broken_target_exists
        fi
        rm "$state/publish.intent" || fail claim_remove
        ln -s "$external_path" "$state/publish.intent" || fail claim_symlink
        [ -L "$state/publish.intent" ] &&
            [ "$(readlink "$state/publish.intent")" = "$external_path" ] || fail claim_link_shape
        if [ "$mode" = broken-symlink ]; then
            [ ! -e "$state/publish.intent" ] || fail claim_link_not_broken
        fi
        printf '%s\n' "$external_path" > "$out/claim.link"
        ls -ldn "$state/publish.intent" > "$out/claim.symlink.ls" || fail claim_link_stat
        printf '%s\n' "$before_stat" > "$out/external.stat.before"
        printf '%s\n' "$before" > "$out/external.sha256.before"
        printf '%s %s\n' "$pub_pid" "$pub_start" > "$out/publisher.pidstart"
    fi
    read -r pb pn pr prepared expiry < "$state/launch.prepare" || fail claim_prepare_read
    [ "$pb" = "$boot" ] && [ "$pn" = "$nonce" ] && [ "$pr" = root ] &&
        num "$prepared" && num "$expiry" &&
        [ "$expiry" -eq "$((prepared+6000000000))" ] &&
        [ "$(cat "$state/launch.prepare")" = "$pb $pn $pr $prepared $expiry" ] || fail claim_prepare_shape
    release_now=$($bin clock) || fail claim_release_clock
    num "$release_now" && [ "$release_now" -lt "$expiry" ] &&
        [ "$((tt-release_now))" -ge 11000000000 ] || fail claim_release_late
    printf '%s %s %s %s %s\n' "$prepared" "$expiry" "$release_now" "$tt" "$((tt-release_now))" > "$out/admission.ns"
    live "$pub_pid" "$pub_start" || fail pub_changed_before_release
    rm "$marker" || fail pause_release
    if wait "$pub_pid"; then fail replaced_passed; else publish_rc=$?; fi
    printf '%s\n' "$publish_rc" > "$out/publish.rc"
    [ "$publish_rc" -eq 2 ] || fail replaced_rc
    gone "$pub_pid" "$pub_start" || fail pub_not_gone
    pub_pid=
    [ ! -e "$state/launch.target" ] && [ ! -L "$state/launch.target" ] || fail replaced_target
    if [ "$mode" = replace ]; then
        cp "$state/publish.intent" "$out/claim.replaced" || fail claim_replaced_archive
        stat -c '%u:%g:%a:%h:%s:%d:%i' "$state/publish.intent" > "$out/claim.replaced.stat" || fail claim_replaced_stat
        sha256sum "$state/publish.intent" > "$out/claim.replaced.sha256" || fail claim_replaced_sha
        cp "$tmp" "$out/launch.target.tmp" || fail temp_archive
        stat -c '%u:%g:%a:%h:%s' "$tmp" > "$out/launch.target.tmp.stat" || fail temp_stat
        sha256sum "$tmp" > "$out/launch.target.tmp.sha256" || fail temp_sha
    fi
    if [ "$mode" = symlink ] || [ "$mode" = broken-symlink ]; then
        [ -L "$state/publish.intent" ] &&
            [ "$(readlink "$state/publish.intent")" = "$external_path" ] &&
            [ "$(stat -c '%d:%i:%u:%g:%a:%h:%s' "$out/external")" = "$before_stat" ] &&
            [ "$(sha256sum "$out/external")" = "$before" ] || fail external_write
        if [ "$mode" = broken-symlink ]; then
            [ ! -e "$external_path" ] && [ ! -L "$external_path" ] || fail broken_target_write
        fi
        stat -c '%d:%i:%u:%g:%a:%h:%s' "$out/external" > "$out/external.stat.after" || fail sentinel_stat_after
        sha256sum "$out/external" > "$out/external.sha256.after" || fail sentinel_sha_after
    fi
    repeat_refused;;
malformed-marker)
    marker=/tmp/wmesh-rtt-preopen-vm-after-claim-$nonce
    ln -s "$out/foreign" "$marker" || fail marker_symlink
    if run_foreground; then fail marker_passed; fi
    [ ! -e "$state/launch.target" ] && [ ! -L "$state/launch.target" ] || fail marker_target
    repeat_refused;;
timeout)
    marker=/tmp/wmesh-rtt-preopen-vm-after-claim-$nonce
    printf 'armed\n' > "$marker"
    start_pub
    wait_entered after-claim
    if wait "$pub_pid"; then fail timeout_passed; fi
    pub_pid=
    [ ! -e "$state/launch.target" ] && [ ! -L "$state/launch.target" ] || fail timeout_target
    repeat_refused;;
*) fail mode;;
esac
printf '%s\n' "$(ip -4 -o addr show dev br-lan)" > "$out/addr.after"
printf '%s\n' "$(ip -4 route get 192.168.1.2 from 192.168.1.1)" > "$out/route.after"
[ "$(cat "$out/addr.after")" = "$before_addr" ] &&
    [ "$(cat "$out/route.after")" = "$before_route" ] || fail network_changed
printf 'rtt_target_publish_%s=passed\n' "$mode"

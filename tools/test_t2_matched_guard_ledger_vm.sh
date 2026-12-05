#!/bin/sh
# Source-only disposable procd interleaving fixture. No T2 use.
set -eu
umask 077
proto=$1; out=$2
[ -f /tmp/wmesh-disposable-vm-authorized ] && [ ! -L /tmp/wmesh-disposable-vm-authorized ] || exit 2
[ ! -e "$out" ] && [ ! -L "$out" ] || exit 2
mkdir -m 0700 "$out"
ip -o link show > "$out/network-before.links" || exit 2
ip -4 -o addr show > "$out/network-before.addr" || exit 2
ip -4 route show table all > "$out/network-before.routes" || exit 2
fail() { echo "ledger_fixture_error=$1" >&2; exit 2; }
num() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
pair() {
    [ -e "/proc/$1" ] || return 1
    line=$(cat "/proc/$1/stat") || return 1
    case "$line" in "$1 "*') '*) :;; *) return 1;; esac
    tail=${line##*) }; set -- $tail
    [ "$#" -ge 20 ] && num "${20}" || return 1
    printf '%s %s\n' "$1" "${20}"
}
gone() {
    [ -e "/proc/$1" ] || return 0
    value=$(pair "$1") || return 1
    read -r status start <<EOF
$value
EOF
    [ "$start" != "$2" ] || [ "$status" = Z ] || [ "$status" = X ]
}
service_absent() {
    [ "$(ubus -S call service list "{\"name\":\"$service\"}")" = '{}' ]
}
no_watcher_process() {
    target_trial=$1
    for procdir in /proc/[0-9]*; do
        [ -e "$procdir" ] || continue
        if [ -r "$procdir/cmdline" ]; then
            command=$(tr '\000' ' ' < "$procdir/cmdline") || {
                [ ! -e "$procdir" ] && continue
                return 1
            }
            [ "$command" != "/bin/sh $proto watch $target_trial " ] || return 1
        elif [ -e "$procdir" ]; then
            return 1
        fi
    done
}
ready() {
    [ -f "$state/watch.ready" ] && [ ! -L "$state/watch.ready" ] || return 1
    read -r rb rn seq pid start < "$state/watch.ready" || return 1
    [ "$rn" = "$trial" ] && num "$pid" && num "$start" || return 1
    value=$(pair "$pid") || return 1
    read -r status actual <<EOF
$value
EOF
    [ "$actual" = "$start" ] && [ "$status" != Z ] && [ "$status" != X ]
}
wait_for() {
    label=$1; shift
    i=0
    until "$@"; do i=$((i+1)); [ "$i" -le 20 ] || fail "$label"; sleep 1; done
}
archive_active() {
    label=$1
    ready || fail archive_ready
    listing=$(ubus -S call service list "{\"name\":\"$service\"}") || fail archive_service_read
    printf '%s\n' "$listing" > "$out/$trial-$label.service.json" || fail archive_service_write
    service_pid=$(jsonfilter -s "$listing" -e "@[\"$service\"].instances.instance1.pid") || fail archive_pid_read
    [ "$service_pid" = "$pid" ] || fail archive_pid_mismatch
    cat "/proc/$pid/stat" > "$out/$trial-$label.proc.stat" || fail archive_proc_write
    cp "$state/watch.ready" "$out/$trial-$label.ready" || fail archive_ready_write
    cp "$state/watch.gen.$seq" "$out/$trial-$label.generation" || fail archive_generation_write
}
archive_terminal() {
    label=$1
    ubus -S call service list "{\"name\":\"$service\"}" \
        > "$out/$trial-$label.service.json" || fail terminal_service_archive
    [ "$(cat "$out/$trial-$label.service.json")" = '{}' ] || fail terminal_service_not_absent
    for gen in "$state"/watch.gen.*; do
        [ -e "$gen" ] || continue
        read -r gb gn gs gp gt < "$gen" || fail terminal_generation_read
        gone "$gp" "$gt" || fail terminal_generation_live
        if [ -e "/proc/$gp" ]; then
            [ -r "/proc/$gp/stat" ] || fail terminal_proc_unreadable
            cat "/proc/$gp/stat" > "$out/$trial-$label.$gp.stat" || fail terminal_proc_archive
        else
            printf 'absent\n' > "$out/$trial-$label.$gp.stat" || fail terminal_proc_archive
        fi
    done
    [ -e "$state/watch.freeze" ] && [ -e "$state/disarmed" ] &&
        [ ! -e "$state/quarantine" ] || fail terminal_marker
}
prepare() {
    trial=$1; state=/tmp/run/wmesh-pilot-ledger-vm-$trial
    service=wmesh-pilot-ledger-vm-$trial; init=/etc/init.d/$service
    [ ! -e "$state" ] && [ ! -L "$state" ] && [ ! -e "$init" ] && [ ! -L "$init" ] &&
        service_absent || fail prior_case
    /bin/sh "$proto" init "$trial" > "$out/$trial-init.txt" || fail init
    cat > "$init" <<EOF
#!/bin/sh /etc/rc.common
USE_PROCD=1
START=99
start_service() {
    procd_open_instance instance1
    procd_set_param command /bin/sh "$proto" watch "$trial"
    procd_set_param respawn 1 1 5
    procd_close_instance
}
EOF
    chmod 0700 "$init"
}
start() {
    "$init" start || fail procd_start
    wait_for ready ready
    first_pid=$pid; first_start=$start
    archive_active initial
}
stop_and_disarm() {
    /bin/sh "$proto" stop "$trial" > "$out/$trial-stop.txt" || fail stop
    "$init" stop || fail procd_stop
    wait_for service_absent service_absent
    gone "$first_pid" "$first_start" || fail watcher_not_gone
    /bin/sh "$proto" disarm "$trial" > "$out/$trial-disarm.txt" || fail disarm
    [ -f "$state/watch.freeze" ] && [ -f "$state/disarmed" ] &&
        [ ! -e "$state/quarantine" ] && service_absent || fail terminal
    archive_terminal terminal
    tar -cf "$out/$trial-state.tar" -C /tmp/run "wmesh-pilot-ledger-vm-$trial" || fail archive
}

trial=11111111111111111111111111111111
prepare "$trial"; start
kill -KILL "$first_pid" || fail watcher_kill
old_pid=$first_pid; old_start=$first_start
respawned() { ready && [ "$pid" != "$old_pid" ] && gone "$old_pid" "$old_start"; }
wait_for respawned respawned
second_pid=$pid; second_start=$start
archive_active respawned
/bin/sh "$proto" launch "$trial" > "$out/$trial-launch.txt" || fail launch_after_respawn
stop_and_disarm
gone "$second_pid" "$second_start" &&
    [ -f "$state/watch.gen.000001" ] && [ -f "$state/watch.gen.000002" ] &&
    [ ! -e "$state/watch.gen.000003" ] || fail two_generation_terminal
echo ledger_procd_respawn_terminal=passed

trial=22222222222222222222222222222222
prepare "$trial"
/bin/sh "$proto" stop "$trial" > "$out/$trial-stop-first.txt" || fail stop_first
"$init" start || fail stop_first_procd_start
sleep 2
[ ! -e "$state/watch.gen.000001" ] && [ ! -e "$state/launch.intent" ] || fail stop_first_late_generation
"$init" stop || fail stop_first_procd_stop
wait_for service_absent service_absent
bad_target=/tmp/wmesh-pilot-ledger-vm-never-create
[ ! -e "$bad_target" ] && [ ! -L "$bad_target" ] || fail bad_target_collision
ln -s "$bad_target" "$state/quarantine" || fail symlink_fault_setup
if /bin/sh "$proto" disarm "$trial" > "$out/$trial-symlink-disarm.txt" 2>&1; then
    fail broken_symlink_quarantine_accepted
fi
[ ! -e "$bad_target" ] && [ -L "$state/quarantine" ] || fail symlink_fault_modified
rm "$state/quarantine" || fail symlink_fault_cleanup
ln -s "$bad_target" "$state/child.6.owner" || fail child_symlink_setup
if /bin/sh "$proto" disarm "$trial" > "$out/$trial-child-symlink-disarm.txt" 2>&1; then
    fail zero_generation_child_accepted
fi
[ ! -e "$bad_target" ] && [ -L "$state/child.6.owner" ] &&
    [ -f "$state/quarantine" ] && [ ! -L "$state/quarantine" ] || fail child_symlink_fault_readback
rm "$state/child.6.owner" "$state/quarantine" || fail child_symlink_cleanup
ln -s "$bad_target" "$state/launch.5.intent" || fail intent_symlink_setup
if /bin/sh "$proto" disarm "$trial" > "$out/$trial-intent-symlink-disarm.txt" 2>&1; then
    fail zero_generation_intent_accepted
fi
[ ! -e "$bad_target" ] && [ -L "$state/launch.5.intent" ] &&
    [ -f "$state/quarantine" ] && [ ! -L "$state/quarantine" ] || fail intent_symlink_fault_readback
rm "$state/launch.5.intent" "$state/quarantine" || fail intent_symlink_cleanup
/bin/sh "$proto" disarm "$trial" > "$out/$trial-disarm.txt" || fail stop_first_disarm
[ -f "$state/watch.freeze" ] && [ -f "$state/disarmed" ] &&
    [ ! -e "$state/watch.gen.000001" ] && [ ! -e "$state/watch.initial" ] &&
    [ ! -e "$state/watch.ready" ] && [ ! -e "$state/active" ] &&
    [ ! -e "$state/quarantine" ] || fail zero_generation_terminal
archive_terminal zero-terminal
echo ledger_stop_before_watch_no_generation=passed

trial=33333333333333333333333333333333
prepare "$trial"
touch /tmp/wmesh-pilot-ledger-vm-pause-before-gen
"$init" start || fail paused_procd_start
paused() { [ -f "$state/pause-before-gen.entered" ]; }
wait_for paused paused
/bin/sh "$proto" stop "$trial" > "$out/$trial-contended-stop.txt" 2>&1 & stop_pid=$!
sleep 1
[ ! -e "$state/stop.request" ] && [ ! -e "$state/watch.gen.000001" ] || fail stop_crossed_lock
rm /tmp/wmesh-pilot-ledger-vm-pause-before-gen
wait "$stop_pid" || fail contended_stop
wait_for ready ready
first_pid=$pid; first_start=$start
"$init" stop || fail contended_procd_stop
wait_for service_absent service_absent
gone "$first_pid" "$first_start" || fail contended_watcher_alive
/bin/sh "$proto" disarm "$trial" > "$out/$trial-disarm.txt" || fail contended_disarm
[ -f "$state/watch.gen.000001" ] && [ ! -e "$state/watch.gen.000002" ] || fail contended_generation_count
echo ledger_registration_stop_serialized=passed

trial=44444444444444444444444444444444
prepare "$trial"; start
/bin/sh "$proto" stop "$trial" > "$out/$trial-stop.txt" || fail freeze_stop
"$init" stop || fail freeze_procd_stop
wait_for service_absent service_absent
gone "$first_pid" "$first_start" || fail freeze_watcher_alive
touch /tmp/wmesh-pilot-ledger-vm-pause-after-freeze
/bin/sh "$proto" disarm "$trial" > "$out/$trial-disarm.txt" 2>&1 & disarm_pid=$!
frozen() { [ -e "$state/pause-after-freeze.entered" ] && [ -e "$state/watch.freeze" ]; }
wait_for frozen frozen
/bin/sh "$proto" watch "$trial" > "$out/$trial-late-watch.txt" 2>&1 & late_pid=$!
sleep 1
[ ! -e "$state/watch.gen.000002" ] && [ ! -e "$state/disarmed" ] || fail freeze_interleaving
rm /tmp/wmesh-pilot-ledger-vm-pause-after-freeze
wait "$disarm_pid" || fail freeze_disarm
wait "$late_pid" || fail late_watcher_rejected
[ ! -e "$state/watch.gen.000002" ] && [ -f "$state/disarmed" ] &&
    [ ! -e "$state/quarantine" ] || fail late_generation_after_disarm
echo ledger_freeze_registration_serialized=passed

# Removal child is stalled before its ownership receipt. Stop must bound and
# drain it, retain quarantine, and never claim terminal after release.
trial=55555555555555555555555555555555
prepare "$trial"
touch /tmp/wmesh-pilot-ledger-vm-pause-before-remove-owner
/bin/sh "$proto" stop "$trial" > "$out/$trial-stop.txt" 2>&1 & stop_pid=$!
before_owner() { [ -f "$state/active.remove.before-owner" ]; }
wait_for before_owner before_owner
read -r rb rn rp rs < "$state/active.remove.before-owner" || fail before_owner_read
[ "$rb" = "$(cat /proc/sys/kernel/random/boot_id)" ] && [ "$rn" = "$trial" ] &&
    num "$rp" && num "$rs" || fail before_owner_identity
if wait "$stop_pid"; then fail preowner_stop_succeeded; fi
gone "$rp" "$rs" || fail preowner_child_live
rm /tmp/wmesh-pilot-ledger-vm-pause-before-remove-owner || fail preowner_release
sleep 1
[ -f "$state/stop.request" ] && [ -f "$state/quarantine" ] &&
    [ -f "$state/active" ] && [ ! -e "$state/active.remove.owner" ] &&
    [ ! -e "$state/active.remove.done" ] || fail preowner_false_terminal
if /bin/sh "$proto" disarm "$trial" > "$out/$trial-disarm.txt" 2>&1; then
    fail preowner_disarm_succeeded
fi
tar -cf "$out/$trial-quarantine-state.tar" -C /tmp/run "wmesh-pilot-ledger-vm-$trial" || fail preowner_archive
rm "$init" || fail preowner_init_cleanup
rm -r "$state" || fail preowner_state_cleanup
echo ledger_remove_preowner_quarantine=passed

# Child has a complete receipt but cannot respond to TERM. KILL must drain it
# within the stop bound; active and quarantine must remain fail-closed.
trial=66666666666666666666666666666666
prepare "$trial"
touch /tmp/wmesh-pilot-ledger-vm-pause-active-rm
/bin/sh "$proto" stop "$trial" > "$out/$trial-stop.txt" 2>&1 & stop_pid=$!
remove_entered() { [ -f "$state/active.remove.entered" ] && [ -f "$state/active.remove.owner" ]; }
wait_for remove_entered remove_entered
read -r rb rn rp rs < "$state/active.remove.owner" || fail hung_owner_read
[ "$rn" = "$trial" ] && num "$rp" && num "$rs" || fail hung_owner_identity
kill -STOP "$rp" || fail hung_child_stop
if wait "$stop_pid"; then fail hung_remove_stop_succeeded; fi
gone "$rp" "$rs" || fail hung_remove_child_live
rm /tmp/wmesh-pilot-ledger-vm-pause-active-rm || fail hung_remove_release
[ -f "$state/active.remove.term" ] && [ -f "$state/active.remove.kill" ] &&
    [ -f "$state/active" ] && [ -f "$state/quarantine" ] &&
    [ ! -e "$state/active.remove.done" ] || fail hung_remove_false_terminal
if /bin/sh "$proto" disarm "$trial" > "$out/$trial-disarm.txt" 2>&1; then
    fail hung_remove_disarm_succeeded
fi
tar -cf "$out/$trial-quarantine-state.tar" -C /tmp/run "wmesh-pilot-ledger-vm-$trial" || fail hung_remove_archive
rm "$init" || fail hung_remove_init_cleanup
rm -r "$state" || fail hung_remove_state_cleanup
echo ledger_remove_hung_child_quarantine=passed

# Parent death after owner receipt releases FD9; the exact child may finish
# late, but stop.request blocks registration/launch and retry settles it.
trial=77777777777777777777777777777777
prepare "$trial"
touch /tmp/wmesh-pilot-ledger-vm-pause-active-rm
/bin/sh "$proto" stop "$trial" > "$out/$trial-stop.txt" 2>&1 & stop_pid=$!
wait_for remove_entered remove_entered
read -r rb rn rp rs < "$state/active.remove.owner" || fail late_owner_read
[ "$rn" = "$trial" ] && num "$rp" && num "$rs" || fail late_owner_identity
stop_value=$(pair "$stop_pid") || fail late_stop_proc
read -r stop_status stop_start <<EOF
$stop_value
EOF
kill -KILL "$stop_pid" || fail late_stop_kill
if wait "$stop_pid"; then fail killed_stop_succeeded; fi
gone "$stop_pid" "$stop_start" || fail killed_stop_live
[ -f "$state/stop.request" ] && [ ! -e "$state/active.remove.done" ] || fail late_stop_false_terminal
rm /tmp/wmesh-pilot-ledger-vm-pause-active-rm || fail late_remove_release
late_removed() { gone "$rp" "$rs" && [ ! -e "$state/active" ]; }
wait_for late_remove late_removed
/bin/sh "$proto" stop "$trial" > "$out/$trial-retry-stop.txt" || fail late_retry_stop
[ -f "$state/active.remove.done" ] && [ ! -e "$state/quarantine" ] || fail late_retry_terminal
/bin/sh "$proto" disarm "$trial" > "$out/$trial-disarm.txt" || fail late_retry_disarm
archive_terminal late-terminal
echo ledger_remove_parent_kill_late_retry=passed

# Parent dies before owner receipt; child still owns only the single late
# unlink, and a retry must reconcile it under the same stop intent.
trial=88888888888888888888888888888888
prepare "$trial"
touch /tmp/wmesh-pilot-ledger-vm-pause-before-remove-owner
/bin/sh "$proto" stop "$trial" > "$out/$trial-stop.txt" 2>&1 & stop_pid=$!
wait_for before_owner before_owner
read -r rb rn rp rs < "$state/active.remove.before-owner" || fail early_owner_read
[ "$rn" = "$trial" ] && num "$rp" && num "$rs" || fail early_owner_identity
stop_value=$(pair "$stop_pid") || fail early_stop_proc
read -r stop_status stop_start <<EOF
$stop_value
EOF
kill -KILL "$stop_pid" || fail early_stop_kill
if wait "$stop_pid"; then fail killed_early_stop_succeeded; fi
gone "$stop_pid" "$stop_start" || fail killed_early_stop_live
[ -f "$state/stop.request" ] && [ -f "$state/active" ] &&
    [ ! -e "$state/active.remove.owner" ] && [ ! -e "$state/active.remove.done" ] || fail early_false_terminal
rm /tmp/wmesh-pilot-ledger-vm-pause-before-remove-owner || fail early_remove_release
wait_for early_late_remove late_removed
/bin/sh "$proto" stop "$trial" > "$out/$trial-retry-stop.txt" || fail early_retry_stop
[ -f "$state/active.remove.done" ] && [ ! -e "$state/quarantine" ] || fail early_retry_terminal
/bin/sh "$proto" disarm "$trial" > "$out/$trial-disarm.txt" || fail early_retry_disarm
archive_terminal early-terminal
echo ledger_remove_parent_kill_preowner_retry=passed

# The owner exists, but the parent's exact /proc read becomes unknown. Stop
# must quarantine; releasing the child later cannot make disarm succeed.
trial=99999999999999999999999999999999
prepare "$trial"
touch /tmp/wmesh-pilot-ledger-vm-pause-active-rm
touch /tmp/wmesh-pilot-ledger-vm-force-remove-proc-unknown
/bin/sh "$proto" stop "$trial" > "$out/$trial-stop.txt" 2>&1 & stop_pid=$!
wait_for remove_entered remove_entered
read -r rb rn rp rs < "$state/active.remove.owner" || fail unknown_owner_read
[ "$rn" = "$trial" ] && num "$rp" && num "$rs" || fail unknown_owner_identity
if wait "$stop_pid"; then fail unknown_proc_stop_succeeded; fi
[ -f "$state/quarantine" ] && [ -f "$state/active" ] &&
    [ ! -e "$state/active.remove.done" ] || fail unknown_proc_false_terminal
rm /tmp/wmesh-pilot-ledger-vm-force-remove-proc-unknown \
   /tmp/wmesh-pilot-ledger-vm-pause-active-rm || fail unknown_proc_release
wait_for unknown_late_remove late_removed
if /bin/sh "$proto" disarm "$trial" > "$out/$trial-disarm.txt" 2>&1; then
    fail unknown_proc_disarm_succeeded
fi
tar -cf "$out/$trial-quarantine-state.tar" -C /tmp/run "wmesh-pilot-ledger-vm-$trial" || fail unknown_archive
rm "$init" || fail unknown_init_cleanup
rm -r "$state" || fail unknown_state_cleanup
echo ledger_remove_unknown_proc_quarantine=passed

for case_trial in 11111111111111111111111111111111 22222222222222222222222222222222 \
                  33333333333333333333333333333333 44444444444444444444444444444444 \
                  77777777777777777777777777777777 88888888888888888888888888888888; do
    case_service=wmesh-pilot-ledger-vm-$case_trial
    [ "$(ubus -S call service list "{\"name\":\"$case_service\"}")" = '{}' ] || fail terminal_service
    no_watcher_process "$case_trial" || fail terminal_orphan_watcher
    case_state=/tmp/run/$case_service
    case_init=/etc/init.d/$case_service
    for gen in "$case_state"/watch.gen.*; do
        [ -e "$gen" ] || continue
        read -r gb gn gs gp gt < "$gen" || fail terminal_generation_read
        gone "$gp" "$gt" || fail terminal_generation_live
    done
    [ -f "$case_init" ] && [ ! -L "$case_init" ] && [ "$(stat -c '%u:%a' "$case_init")" = 0:700 ] || fail terminal_init_identity
    for link in /etc/rc.d/*"$case_service"; do [ ! -e "$link" ] && [ ! -L "$link" ] || fail unexpected_boot_link; done
    tar -cf "$out/$case_trial-final-state.tar" -C /tmp/run "$case_service" || fail terminal_archive
    rm "$case_init" || fail init_cleanup
    rm -r "$case_state" || fail state_cleanup
    [ ! -e "$case_init" ] && [ ! -e "$case_state" ] || fail cleanup_readback
done
ip -o link show > "$out/network-after.links" || fail network_after
ip -4 -o addr show > "$out/network-after.addr" || fail network_after
ip -4 route show table all > "$out/network-after.routes" || fail network_after
cmp "$out/network-before.links" "$out/network-after.links" >/dev/null || fail network_links_changed
cmp "$out/network-before.addr" "$out/network-after.addr" >/dev/null || fail network_addr_changed
cmp "$out/network-before.routes" "$out/network-after.routes" >/dev/null || fail network_routes_changed
echo ledger_network_restored=passed
echo ledger_fixture=passed

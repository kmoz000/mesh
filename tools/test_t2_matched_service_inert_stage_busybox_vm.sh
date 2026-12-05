#!/bin/sh
# Disposable OpenWrt QEMU only. Never run on T2 hardware.
set -eu
umask 077

render=$1
out=$2
sentinel=/tmp/wmesh-disposable-vm-authorized
guard_dir=/tmp/run/wmesh-matched-service-v1-root-trial-watch
procd_name=wmesh-matched-service-v1-root-vm-watch
after_ready=/tmp/wmesh-inert-vm-after-owner.ready
after_release=/tmp/wmesh-inert-vm-after-owner.release
before_ready=/tmp/wmesh-inert-vm-before-owner.ready
before_release=/tmp/wmesh-inert-vm-before-owner.release

fail() { printf 'inert_busybox_vm_error=%s\n' "$1" >&2; exit 2; }
numeric() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
proc_pair() {
    numeric "$1" && [ -r "/proc/$1/stat" ] || return 1
    line=$(cat "/proc/$1/stat") || return 1
    case "$line" in "$1 "*') '*) :;; *) return 1;; esac
    tail=${line##*) }
    set -- $tail
    [ "$#" -ge 20 ] || return 1
    state=$1
    shift 19
    numeric "$1" && printf '%s %s\n' "$state" "$1"
}
same_live() {
    pair=$(proc_pair "$1") || return 1
    read -r state actual <<EOF
$pair
EOF
    [ "$actual" = "$2" ] && [ "$state" != Z ] && [ "$state" != X ]
}
exact_gone() {
    [ ! -e "/proc/$1" ] && return 0
    pair=$(proc_pair "$1") || return 1
    read -r state actual <<EOF
$pair
EOF
    [ "$actual" != "$2" ] || [ "$state" = Z ] || [ "$state" = X ]
}
wait_file() {
    name=$1
    count=0
    while [ ! -f "$name" ]; do
        count=$((count+1))
        [ "$count" -le 15 ] || fail "wait_file:$name"
        sleep 1
    done
}
expect_failure() {
    label=$1
    shift
    if "$@" > "$out/$label.stdout" 2> "$out/$label.stderr"; then
        fail "unexpected_success:$label"
    else
        rc=$?
        printf '%s\n' "$rc" > "$out/$label.rc"
    fi
}
owner_exact() {
    [ -d "$stage" ] && [ ! -L "$stage" ] &&
    [ "$(stat -c '%u:%a' "$stage")" = 0:700 ] &&
    [ -f "$stage/.owner" ] && [ ! -L "$stage/.owner" ] &&
    [ "$(stat -c '%u:%a:%h' "$stage/.owner")" = 0:600:1 ] &&
    [ "$(cat "$stage/.owner")" = "$owner" ]
}
snapshot() {
    name=$1
    {
        printf 'boot=%s\n' "$(cat /proc/sys/kernel/random/boot_id)"
        printf 'stage=%s\n' "$stage"
        if [ -e "$stage" ] || [ -L "$stage" ]; then
            stat -c 'stage_stat=%F:%u:%a:%h:%i' "$stage"
            find "$stage" -mindepth 1 -maxdepth 1 -print
            [ ! -f "$stage/.owner" ] || {
                stat -c 'owner_stat=%F:%u:%a:%h:%i' "$stage/.owner"
                sha256sum "$stage/.owner"
            }
        else
            printf 'stage=absent\n'
        fi
        ubus -S call service list "{\"name\":\"$procd_name\"}"
    } > "$out/$name.snapshot"
}

[ "$#" -eq 2 ] || fail args
[ "$(id -u)" = 0 ] && grep -qi openwrt /etc/os-release || fail openwrt
[ -f "$sentinel" ] && [ ! -L "$sentinel" ] &&
    [ "$(stat -c '%u:%a' "$sentinel")" = 0:600 ] &&
    [ "$(cat "$sentinel")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] || fail sentinel
[ ! -e /sys/class/net/eth5 ] && [ ! -e /sys/class/net/wmbhsta0 ] &&
    [ ! -e /sys/class/net/wmbhsta1 ] || fail t2_interface
vm_addrs=$(ip -4 -o addr show) || fail address_read
case "$vm_addrs" in
    *192.168.24.245*|*192.168.24.250*|*10.98.*|*10.99.*|*10.255.255.*) fail t2_address;;
esac
{ cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null || :; } |
    tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt' || fail qemu_identity
ls /sys/bus/virtio/devices/virtio* >/dev/null 2>&1 || fail virtio
[ -d "$render" ] && [ ! -L "$render" ] && [ ! -e "$out" ] || fail input
mkdir "$out"
stage=$(cat "$render/stage-path.txt") || fail stage_path
owner=$(cat "$render/owner.txt") || fail owner
case "$stage" in /tmp/wmesh-matched-inert.0123456789abcdef01234567.root) :;; *) fail stage_shape;; esac
[ ! -e "$stage" ] && [ ! -L "$stage" ] &&
    [ ! -e "$guard_dir" ] && [ ! -L "$guard_dir" ] || fail prior_state
for marker in "$after_ready" "$after_release" "$before_ready" "$before_release"; do
    [ ! -e "$marker" ] && [ ! -L "$marker" ] || fail prior_pause_marker
done
listing=$(ubus -S call service list "{\"name\":\"$procd_name\"}") || fail procd_read
[ "$listing" = '{}' ] || fail foreign_service
sh "$render/inventory.sh" > "$out/inventory-before.txt" || fail initial_inventory

# Normal generated shell: exact owner, payload, inspection, retirement.
sh "$render/create.sh" > "$out/normal-create.txt" || fail normal_create
owner_exact || fail normal_owner
snapshot normal_created
sh "$render/transfer.sh" < "$render/payload.bin" > "$out/normal-transfer.txt" || fail normal_transfer
sh "$render/inspect.sh" > "$out/normal-inspect.txt" || fail normal_inspect
snapshot normal_staged
sh "$render/retire.sh" > "$out/normal-retire.txt" || fail normal_retire
[ ! -e "$stage" ] && [ ! -L "$stage" ] || fail normal_residue
snapshot normal_retired
printf 'inert_busybox_normal=passed\n'

# Local guest completion with stdout discarded. This is not SSH transport loss.
sh "$render/create.sh" > /dev/null || fail remote_completion
owner_exact || fail lost_reply_owner
snapshot lost_reply_before
sh "$render/retire.sh" > "$out/lost-reply-retire.txt" || fail lost_reply_retire
[ ! -e "$stage" ] && [ ! -L "$stage" ] || fail lost_reply_residue
printf 'inert_busybox_local_discarded_reply=passed\n'

# Kill exact local shell after owner commit, before final path receipt.
sh "$render/create-after-owner-pause.sh" > "$out/after-owner.stdout" 2> "$out/after-owner.stderr" &
after_pid=$!
after_pair=$(proc_pair "$after_pid") || fail after_pid
read -r after_state after_start <<EOF
$after_pair
EOF
wait_file "$after_ready"
same_live "$after_pid" "$after_start" || fail after_owner_identity
owner_exact || fail after_owner_receipt
kill -KILL "$after_pid" || fail after_owner_kill
wait "$after_pid" || :
exact_gone "$after_pid" "$after_start" || fail after_owner_exit
snapshot after_owner_kill
sh "$render/retire.sh" > "$out/after-owner-retire.txt" || fail after_owner_retire
[ ! -e "$stage" ] && [ ! -L "$stage" ] || fail after_owner_residue
printf 'release\n' > "$after_release"
sleep 1
[ ! -e "$stage" ] && [ ! -L "$stage" ] &&
    exact_gone "$after_pid" "$after_start" || fail after_owner_late_recreate
[ -f "$after_release" ] && [ ! -L "$after_release" ] &&
    [ "$(stat -c '%u:%a' "$after_release")" = 0:600 ] || fail release_owner
rm "$after_release" || fail release_cleanup
printf 'inert_busybox_local_kill_after_owner=passed\n'

# Kill after exclusive mkdir but before owner write: must quarantine.
sh "$render/create-before-owner-pause.sh" > "$out/before-owner.stdout" 2> "$out/before-owner.stderr" &
before_pid=$!
before_pair=$(proc_pair "$before_pid") || fail before_pid
read -r before_state before_start <<EOF
$before_pair
EOF
wait_file "$before_ready"
same_live "$before_pid" "$before_start" || fail before_owner_identity
[ -d "$stage" ] && [ ! -e "$stage/.owner" ] || fail before_owner_state
kill -KILL "$before_pid" || fail before_owner_kill
wait "$before_pid" || :
exact_gone "$before_pid" "$before_start" || fail before_owner_exit
snapshot before_owner_quarantine
expect_failure before_owner_retire sh "$render/retire.sh"
[ -d "$stage" ] && [ ! -e "$stage/.owner" ] &&
    [ "$(stat -c '%u:%a' "$stage")" = 0:700 ] &&
    [ -z "$(find "$stage" -mindepth 1 -maxdepth 1 -print)" ] || fail preowner_quarantine_changed
rmdir "$stage" || fail fixture_preowner_cleanup
printf 'inert_busybox_preowner_quarantine=passed\n'

# Existing foreign owner and symlink must never be modified.
mkdir "$stage" || fail foreign_mkdir
printf 'foreign\n' > "$stage/.owner"
foreign_before=$(sha256sum "$stage/.owner") || fail foreign_hash
expect_failure foreign_create sh "$render/create.sh"
expect_failure foreign_retire sh "$render/retire.sh"
[ "$(sha256sum "$stage/.owner")" = "$foreign_before" ] || fail foreign_modified
snapshot foreign_preserved
rm "$stage/.owner" && rmdir "$stage" || fail fixture_foreign_cleanup
mkdir /tmp/wmesh-inert-vm-symlink-target || fail symlink_target
ln -s /tmp/wmesh-inert-vm-symlink-target "$stage" || fail symlink_create
expect_failure symlink_create_attempt sh "$render/create.sh"
expect_failure symlink_retire_attempt sh "$render/retire.sh"
[ -L "$stage" ] && [ -d /tmp/wmesh-inert-vm-symlink-target ] || fail symlink_modified
rm "$stage" && rmdir /tmp/wmesh-inert-vm-symlink-target || fail fixture_symlink_cleanup
printf 'inert_busybox_foreign_preserved=passed\n'

# Retained guard state directory is an admission block, never removed by inventory.
[ -d /tmp/run ] && [ ! -L /tmp/run ] || fail run_dir
mkdir "$guard_dir" || fail guard_dir_create
printf 'keep\n' > "$guard_dir/sentinel"
guard_before=$(sha256sum "$guard_dir/sentinel") || fail guard_hash
expect_failure retained_guard_inventory sh "$render/inventory.sh"
[ "$(sha256sum "$guard_dir/sentinel")" = "$guard_before" ] || fail guard_modified
rmdir "$guard_dir" 2>/dev/null && fail guard_not_empty || :
rm "$guard_dir/sentinel" && rmdir "$guard_dir" || fail fixture_guard_cleanup
printf 'inert_busybox_retained_guard_rejected=passed\n'

# Actual disposable procd service name must be detected from the full list.
ubus -S call service add '{"name":"wmesh-matched-service-v1-root-vm-watch","instances":{"instance1":{"command":["/bin/sleep","60"]}}}' > "$out/procd-add.txt" || fail procd_add
sleep 1
procd_before=$(ubus -S call service list "{\"name\":\"$procd_name\"}") || fail procd_before
[ "$procd_before" != '{}' ] || fail procd_not_registered
procd_pid=$(jsonfilter -s "$procd_before" -e "@[\"$procd_name\"].instances.instance1.pid") || fail procd_pid
procd_pair=$(proc_pair "$procd_pid") || fail procd_proc
read -r procd_state procd_start <<EOF
$procd_pair
EOF
same_live "$procd_pid" "$procd_start" || fail procd_not_live
expect_failure active_procd_inventory sh "$render/inventory.sh"
procd_after=$(ubus -S call service list "{\"name\":\"$procd_name\"}") || fail procd_after
[ "$procd_after" = "$procd_before" ] || fail procd_modified
same_live "$procd_pid" "$procd_start" || fail procd_pid_changed
printf '%s\n' "$procd_before" > "$out/procd-preserved.json"
printf '%s %s\n' "$procd_pid" "$procd_start" > "$out/procd-owner.txt"
ubus -S call service delete "{\"name\":\"$procd_name\"}" > "$out/procd-delete.txt" || fail procd_delete
attempt=0
while ! exact_gone "$procd_pid" "$procd_start"; do
    attempt=$((attempt+1))
    [ "$attempt" -le 20 ] || fail procd_worker_not_gone
    sleep 1
done
listing=$(ubus -S call service list "{\"name\":\"$procd_name\"}") || fail procd_terminal_read
[ "$listing" = '{}' ] || fail procd_terminal_registered
printf 'inert_busybox_active_procd_rejected=passed\n'

# Wrong boot and checked ubus failure must fail before stage creation.
expect_failure bad_boot sh "$render/create-bad-boot.sh"
[ ! -e "$stage" ] && [ ! -L "$stage" ] || fail bad_boot_created
mock=/tmp/wmesh-inert-vm-mockbin
[ ! -e "$mock" ] && [ ! -L "$mock" ] || fail prior_mock
mkdir "$mock"
printf '#!/bin/sh\nexit 7\n' > "$mock/ubus"
chmod 0700 "$mock/ubus"
expect_failure ubus_failure env PATH="$mock:$PATH" sh "$render/inventory.sh"
rmdir "$mock" 2>/dev/null && fail mock_not_empty || :
rm "$mock/ubus" && rmdir "$mock" || fail fixture_mock_cleanup
[ ! -e "$stage" ] && [ ! -L "$stage" ] || fail fault_residue
sh "$render/inventory.sh" > "$out/inventory-after.txt" || fail final_inventory
for marker in "$after_ready" "$before_ready"; do
    [ -f "$marker" ] && [ ! -L "$marker" ] &&
        [ "$(stat -c '%u:%a' "$marker")" = 0:600 ] || fail marker_owner
    rm "$marker" || fail marker_cleanup
done
for marker in "$after_ready" "$after_release" "$before_ready" "$before_release"; do
    [ ! -e "$marker" ] && [ ! -L "$marker" ] || fail marker_residue
done
printf 'inert_busybox_boot_ubus_rejected=passed\n'
printf 'inert_busybox_vm=passed\n' > "$out/RESULT.txt"

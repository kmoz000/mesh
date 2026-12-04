#!/bin/sh
# Early-boot, one-shot recovery for a pending .39 dual-route candidate.
# Must run before wmeshd START=99 and dual guardian/stack START=97/98.
set -eu
set +x
umask 077

[ "${1:-}" = boot ] || { echo dual_boot_error=usage >&2; exit 1; }
root=${DUAL_RESCUE_TEST_ROOT:-}
if [ -n "$root" ]; then
	[ "${DUAL_RESCUE_VM_TEST:-}" = 1 ] && [ -f "$root/vm-test-authorized" ] || exit 1
	case "$root" in /tmp/*) :;; *) exit 1;; esac
fi
pending=$root/etc/wmeshd/relay39-dual-route.pending
backup=$root/etc/wmeshd/rollback/wmeshd.old
binary=$root/usr/sbin/wmeshd
uci_backup=$root/etc/wmeshd/rollback/wmesh.uci.old
uci_target=$root/etc/config/wmesh
init_backup=$root/etc/wmeshd/rollback/wmeshd.init.old
init_target=$root/etc/init.d/wmeshd
rcdir=$root/etc/rc.d
fail() { echo "dual_boot_error=$1" >&2; exit 1; }
owner_mode() { LC_ALL=C ls -ldn "$1" | awk '{print $1 " " $3}'; }
hash() { sha256sum "$1" | awk '{print $1}'; }
hex64() { printf '%s\n' "$1" | grep -Eq '^[0-9a-f]{64}$'; }
vm_fault() { [ "${DUAL_RESCUE_VM_TEST:-}" != 1 ] || [ "${DUAL_RESCUE_VM_FAIL_AT:-}" != "$1" ] || fail "injected_$1"; }

[ -f "$pending" ] && [ ! -L "$pending" ] || exit 0
[ "$(owner_mode "$pending")" = '-rw------- 0' ] || fail pending_owner_invalid
old_sha=$(sed -n 's/^old_sha=//p' "$pending" | head -n 1)
new_sha=$(sed -n 's/^candidate_sha=//p' "$pending" | head -n 1)
uci_old_sha=$(sed -n 's/^uci_old_sha=//p' "$pending" | head -n 1)
init_old_sha=$(sed -n 's/^init_old_sha=//p' "$pending" | head -n 1)
hex64 "$old_sha" && hex64 "$new_sha" && hex64 "$uci_old_sha" && hex64 "$init_old_sha" && [ "$old_sha" != "$new_sha" ] || fail pending_hash_invalid
[ "${DUAL_RESCUE_VM_TEST:-}" = 1 ] ||
	[ "$old_sha" = ba2f76e6df4ec2155594d78a6ce2fb269d1f67c25faf4c1609dd4b1645e429d3 ] || fail old_binary_provenance_mismatch
[ -f "$backup" ] && [ ! -L "$backup" ] && [ "$(owner_mode "$backup")" = '-rwx------ 0' ] || fail backup_owner_invalid
[ "$(hash "$backup")" = "$old_sha" ] || fail backup_hash_mismatch
[ -f "$uci_backup" ] && [ ! -L "$uci_backup" ] && [ "$(owner_mode "$uci_backup")" = '-rw------- 0' ] && [ "$(hash "$uci_backup")" = "$uci_old_sha" ] || fail uci_backup_invalid
[ -f "$init_backup" ] && [ ! -L "$init_backup" ] && [ "$(owner_mode "$init_backup")" = '-rwx------ 0' ] && [ "$(hash "$init_backup")" = "$init_old_sha" ] || fail init_backup_invalid
[ -f "$binary" ] && [ ! -L "$binary" ] || fail candidate_missing
current=$(hash "$binary") || fail candidate_hash_unreadable
[ "$current" = "$old_sha" ] || [ "$current" = "$new_sha" ] || fail candidate_hash_foreign
defaults=$(ip -4 route show default) || fail route_read_failed
case " $defaults " in *' dev wmbhsta1 '*) fail standby_route_still_present;; esac
# The exact dual services are disabled before they can start at 97/98.
for name in wmesh-relay39-dual-route-guardian wmesh-relay39-dual-route-stack; do
	for link in "$rcdir"/S*"$name"; do [ -L "$link" ] && rm "$link" || [ ! -e "$link" ] || fail boot_link_foreign; done
done
if [ "$current" = "$new_sha" ]; then
	old_kb=$(du -k "$backup" | awk '{print $1}') || fail backup_size_unreadable
	free_kb=$(df -k "$binary" | awk 'END {print $4}') || fail free_space_unreadable
	[ "$free_kb" -ge "$((old_kb + 512))" ] || fail rollback_space_low
	next=$binary.dual-recovery-next
	[ ! -e "$next" ] && [ ! -L "$next" ] || fail partial_copy_present
	trap 'rm -f "$next"' EXIT HUP INT TERM
	cp "$backup" "$next" || fail backup_copy_failed
	[ "$(hash "$next")" = "$old_sha" ] || fail copied_hash_mismatch
	chmod 0700 "$next" || fail copied_mode_failed
	mv "$next" "$binary" || fail atomic_restore_failed
	trap - EXIT HUP INT TERM
fi
[ "$(hash "$binary")" = "$old_sha" ] || fail old_binary_readback_failed
vm_fault after_binary
restore_file() {
	src=$1 dst=$2 expected=$3 mode=$4
	[ -f "$dst" ] && [ ! -L "$dst" ] || fail restore_target_invalid
	[ "$(hash "$dst")" = "$expected" ] && return 0
	next=$dst.dual-recovery-next
	[ ! -e "$next" ] && [ ! -L "$next" ] || fail partial_copy_present
	trap 'rm -f "$next"' EXIT HUP INT TERM
	cp "$src" "$next" || fail backup_copy_failed
	[ "$(hash "$next")" = "$expected" ] || fail copied_hash_mismatch
	chmod "$mode" "$next" || fail copied_mode_failed
	mv "$next" "$dst" || fail atomic_restore_failed
	trap - EXIT HUP INT TERM
	[ "$(hash "$dst")" = "$expected" ] || fail restore_readback_failed
}
restore_file "$uci_backup" "$uci_target" "$uci_old_sha" 0600
vm_fault after_uci
restore_file "$init_backup" "$init_target" "$init_old_sha" 0700
vm_fault after_init
: > "$root/etc/wmeshd/relay39-dual-route.boot-restored"
# Pending stays until the controller verifies old-agent route and telemetry.
echo dual_boot_result=old_binary_restored_pending_verification

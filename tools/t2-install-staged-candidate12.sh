#!/bin/sh
# Router-local wrapper for t2-install-staged-candidate.sh. The detached guard
# restores binary, UCI config, and service payloads if SSH/the caller dies.
# A successful local restart leaves both guards armed until an operator checks
# external traffic and independent management and explicitly commits.
set -eu
role=${ROLE:?set ROLE to root or relay}
expected=${EXPECTED_SHA256:?set EXPECTED_SHA256}
candidate=${CANDIDATE:?set CANDIDATE to staged binary}
trial_id=${TRIAL_ID:?set TRIAL_ID to a unique alphanumeric identifier}
guard=${GUARD_SCRIPT:-/root/t2-candidate12-rollback-guard.sh}
boot_service=${BOOT_SERVICE_SOURCE:-/root/t2-candidate12-boot-guard.sh}
installer=${INSTALLER_SCRIPT:-/root/t2-install-staged-candidate.sh}
delay=${ROLLBACK_SECONDS:-180}
case "$role" in root|relay) ;; *) echo 'invalid role' >&2; exit 2 ;; esac
case "$trial_id" in ''|*[!A-Za-z0-9_-]*) echo 'invalid trial ID' >&2; exit 2 ;; esac
case "$delay" in ''|*[!0-9]*) echo 'invalid rollback delay' >&2; exit 2 ;; esac
[ "$delay" -ge 30 ] && [ "$delay" -le 900 ] || { echo 'rollback delay must be 30..900 seconds' >&2; exit 2; }
[ -f "$guard" ] && [ -f "$boot_service" ] && [ -f "$installer" ] && [ -x "$candidate" ] || { echo 'missing guard, boot service, installer, or candidate' >&2; exit 2; }
[ -f /root/t2-candidate12-rollback-guard.sh ] && cmp "$guard" /root/t2-candidate12-rollback-guard.sh >/dev/null || {
    echo 'boot guard at /root/t2-candidate12-rollback-guard.sh must match active guard' >&2; exit 2;
}
[ "$(sha256sum "$candidate" | awk '{print $1}')" = "$expected" ] || { echo 'candidate hash mismatch' >&2; exit 2; }
[ "$(uci -q get wmesh.global.role)" = "$role" ] || { echo 'role mismatch' >&2; exit 2; }
save_dir=/root/wmeshd-candidate12-$trial_id
boot_target=/etc/init.d/wmeshd-candidate12-rollback
active=/etc/wmeshd-candidate12-rollback.active
[ ! -e "$boot_target" ] && [ ! -e "$active" ] || { echo 'previous boot guard must be resolved first' >&2; exit 2; }
if command -v setsid >/dev/null 2>&1; then
    detach=setsid
elif command -v nohup >/dev/null 2>&1; then
    detach=nohup
else
    echo 'need setsid or nohup for SSH-independent rollback guard' >&2
    exit 2
fi
sh "$guard" snapshot "$role" "$save_dir"
cp "$boot_service" "$boot_target.new.$$"
chmod 0755 "$boot_target.new.$$"
mv -f "$boot_target.new.$$" "$boot_target"
if ! "$boot_target" enable; then
    rm -f "$boot_target"
    echo 'could not enable boot rollback guard' >&2
    exit 1
fi
printf '%s %s\n' "$role" "$save_dir" > "$active.new.$$"
mv -f "$active.new.$$" "$active"
sync
$detach sh "$guard" watch "$role" "$save_dir" "$delay" > "$save_dir/guard.log" 2>&1 </dev/null &
guard_pid=$!
i=0
while [ "$i" -lt 5 ]; do
    [ -f "$save_dir/guard.ready" ] && kill -0 "$guard_pid" 2>/dev/null && break
    sleep 1
    i=$((i + 1))
done
if [ "$i" -eq 5 ]; then
    echo 'rollback guard did not become ready; refusing candidate install' >&2
    exit 1
fi
[ "$(cat "$save_dir/guard.pid")" = "$guard_pid" ] || { echo 'rollback guard PID mismatch' >&2; exit 1; }
printf 'guard_armed_pid=%s rollback_seconds=%s save_dir=%s\n' "$guard_pid" "$delay" "$save_dir"
helper_dir=/tmp/wmeshd-candidate12-helper-$trial_id
if ! mkdir -m 0700 "$helper_dir"; then
    sh "$guard" rollback "$role" "$save_dir"
    exit 1
fi
if ! ROLE="$role" EXPECTED_SHA256="$expected" CANDIDATE="$candidate" BACKUP="$helper_dir/daemon.gz" sh "$installer"; then
    sh "$guard" rollback "$role" "$save_dir"
    exit 1
fi
printf 'PASS staged candidate passed local checks; timer and boot rollback remain armed\n'
printf 'save_dir=%s\n' "$save_dir"
printf 'commit_command=sh %s commit %s %s\n' "$guard" "$role" "$save_dir"

#!/bin/bash
# Offline candidate. Install the watchdog unit and ExecStartPre rescue hook
# before enabling a transaction; production use requires reviewer signoff.
set -euo pipefail
set +x
umask 077

action=${1:-status}
test_root=${PORTAL_ROLLOUT_TEST_ROOT:-}
if [[ -n $test_root ]]; then
  [[ ${PORTAL_ROLLOUT_VM_TEST:-} == 1 && $test_root == /tmp/* && -f $test_root/vm-test-authorized ]] || exit 1
fi
installed=$test_root/opt/wantastic/bin/wantastic-tenant
candidate=$test_root/opt/wantastic/stage/portal-standby-candidate
state=$test_root/opt/wantastic/rollouts/portal-standby-20261203
backup=$state/wantastic-tenant.previous
pending=$state/pending
proof=$state/external.ok
ready=$state/watch.ready
lock=$state/transaction.lock
unit=wantastic-tenant
watch_unit=wantastic-tenant-portal-rollout-watch
start_unit=wantastic-tenant-portal-rollout-start
rollback_unit=wantastic-tenant-portal-rollout-rollback
old_sha=9c17c7d8ba40b7dd1892c4593433b19d9c56f5c4003fce5b8a124cf4d3444a9b
new_sha=25bc1f54316c04aa8508cb0d35e916033d0fe096706260d15137870950769c0f
old_asset=Devices-BrYL2doa.js
old_asset_sha=f4d6edecdf2b1d362c7f6a7411558fcc5be100f7b220d6200c3f10834a0138de
new_asset=Devices-BgDTZs6X.js
new_asset_sha=db284c6be1e7b422e7d19969f3ff8bd5c01954cf784bf12310b63b57e35beef1
if [[ ${PORTAL_ROLLOUT_VM_TEST:-} == 1 ]]; then
  old_sha=${PORTAL_ROLLOUT_TEST_OLD_SHA:?}
  new_sha=${PORTAL_ROLLOUT_TEST_NEW_SHA:?}
  old_asset_sha=${PORTAL_ROLLOUT_TEST_OLD_ASSET_SHA:?}
  new_asset_sha=${PORTAL_ROLLOUT_TEST_NEW_ASSET_SHA:?}
fi

fail() { echo "portal_rollout_error=$1" >&2; exit 1; }
sha() { sha256sum "$1" 9>&- | awk '{print $1}' 9>&-; }
boot() { if [[ ${PORTAL_ROLLOUT_VM_TEST:-} == 1 ]]; then cat "$test_root/run/boot-id" 9>&-; else cat /proc/sys/kernel/random/boot_id 9>&-; fi; }
uptime_s() { if [[ ${PORTAL_ROLLOUT_VM_TEST:-} == 1 ]]; then date +%s 9>&-; else awk '{split($1,a,".");print a[1]}' /proc/uptime 9>&-; fi; }
num() { [[ $1 =~ ^[0-9]+$ ]]; }
starttime() { if [[ ${PORTAL_ROLLOUT_VM_TEST:-} == 1 ]]; then echo "$1"; else sed 's/^.*) //' "/proc/$1/stat" 9>&- | awk '{print $20}' 9>&-; fi; }
expected_uid=0
[[ ${PORTAL_ROLLOUT_VM_TEST:-} != 1 ]] || expected_uid=$(id -u)
owner_mode() {
  if [[ ${PORTAL_ROLLOUT_VM_TEST:-} == 1 ]] && ! stat -c '%u:%a' "$1" >/dev/null 2>&1; then
    stat -f '%u:%Lp' "$1" 9>&-
  else stat -c '%u:%a' "$1" 9>&-; fi
}
owner600() { [[ -f $1 && ! -L $1 && $(owner_mode "$1") == "$expected_uid:600" ]]; }
state_ok() { [[ -d $state && ! -L $state && $(owner_mode "$state") == "$expected_uid:700" ]]; }
field() { sed -n "s/^$2=//p" "$1" 9>&- | head -n 1 9>&-; }
atomic_file() {
  local dst=$1 mode=$2 tmp=$1.next.$$
  [[ ! -e $tmp && ! -L $tmp ]] || return 1
  cat > "$tmp"
  chmod "$mode" "$tmp"
  mv -f "$tmp" "$dst"
}
lock_take() { exec 9>"$lock"; flock -x -w 2 9 || return 1; }
lock_drop() { flock -u 9 || :; exec 9>&-; }
bounded_service() { timeout --signal=TERM --kill-after=2s 25s systemctl "$1" "$unit"; }
copy_timeout=20
[[ ${PORTAL_ROLLOUT_VM_TEST:-} != 1 || -z ${PORTAL_ROLLOUT_TEST_COPY_TIMEOUT:-} ]] || copy_timeout=$PORTAL_ROLLOUT_TEST_COPY_TIMEOUT
bounded_copy() { timeout --signal=TERM --kill-after=2s "${copy_timeout}s" install -m "$1" "$2" "$3"; }
bounded_publish() { timeout --signal=TERM --kill-after=2s 5s mv -f "$1" "$2"; }
service_stopped() {
  local pid active
  active=$(systemctl show --property=ActiveState --value "$unit") || return 1
  [[ $active == inactive || $active == failed ]] || return 1
  pid=$(systemctl show --property=MainPID --value "$unit") || return 1
  [[ $pid == 0 ]]
}
process_is() {
  local want=$1 pid
  systemctl is-active --quiet "$unit" 9>&- || return 1
  if [[ ${PORTAL_ROLLOUT_VM_TEST:-} == 1 ]]; then
    [[ $(cat "$test_root/run/active-sha") == "$want" ]]
    return
  fi
  pid=$(systemctl show --property=MainPID --value "$unit" 9>&-) || return 1
  num "$pid" && (( pid > 1 )) && [[ -r /proc/$pid/exe ]] || return 1
  [[ $(sha "/proc/$pid/exe") == "$want" ]]
}
asset_is() (
  local host=$1 name=$2 want=$3 file
  file=$(mktemp "$state/asset.XXXXXX") || return 1
  trap 'rm -f "$file"' EXIT
  curl -fsS --max-time 5 -H "Host: $host" "http://127.0.0.1:8001/assets/$name" > "$file" 9>&- || return 1
  local actual; actual=$(sha "$file") || return 1
  [[ $actual == "$want" ]]
)
health() {
  local want_sha=$1 name=$2 asset_sha=$3 host html entry chunk
  process_is "$want_sha" || return 1
  for host in console.wantastic.app wantastic.app; do
    html=$(curl -fsS --max-time 5 -H "Host: $host" http://127.0.0.1:8001/ 9>&-) || return 1
    [[ $html == *'<title>Wantastic Console</title>'* ]] || return 1
    entry=$(printf '%s\n' "$html" | grep -oE '/assets/index-[A-Za-z0-9_-]+\.js' | head -n 1) || return 1
    [[ -n $entry ]] || return 1
    chunk=$(curl -fsS --max-time 5 -H "Host: $host" "http://127.0.0.1:8001$entry" 9>&-) || return 1
    [[ $chunk == *"$name"* ]] || return 1
    asset_is "$host" "$name" "$asset_sha" || return 1
  done
}
old_health() { health "$old_sha" "$old_asset" "$old_asset_sha"; }
new_health() { health "$new_sha" "$new_asset" "$new_asset_sha"; }
watch_alive() {
  owner600 "$ready" || return 1
  local b p st got
  read -r b p st < "$ready" || return 1
  [[ $b == "$(boot)" ]] && num "$p" && num "$st" || return 1
  if [[ ${PORTAL_ROLLOUT_VM_TEST:-} == 1 ]]; then kill -0 "$p" 2>/dev/null; return; fi
  [[ -r /proc/$p/stat ]] || return 1
  got=$(starttime "$p") || return 1
  [[ $got == "$st" ]] && kill -0 "$p" 2>/dev/null || return 1
  [[ $(sed 's/^.*) //' "/proc/$p/stat" | cut -c1) != Z ]]
}
pending_valid() {
  owner600 "$pending" || return 1
  [[ $(field "$pending" old_sha) == "$old_sha" && $(field "$pending" new_sha) == "$new_sha" ]] || return 1
  [[ $(field "$pending" txid) =~ ^[0-9a-f-]{36}$ ]]
}
backup_valid() { owner600 "$backup" && [[ $(sha "$backup") == "$old_sha" ]]; }
install_old() {
  backup_valid || return 1
  local current next=$installed.restore.$$
  current=$(sha "$installed") || return 1
  [[ $current == "$old_sha" || $current == "$new_sha" ]] || return 1
  [[ $current == "$old_sha" ]] && return 0
  [[ ! -e $next && ! -L $next ]] || return 1
  bounded_copy 0755 "$backup" "$next" || { rm -f "$next"; return 1; }
  [[ $(sha "$next") == "$old_sha" ]] || { rm -f "$next"; return 1; }
  bounded_publish "$next" "$installed" || { rm -f "$next"; return 1; }
  [[ $(sha "$installed") == "$old_sha" ]]
}
restore_locked() {
  pending_valid && backup_valid || return 1
  local current i
  current=$(sha "$installed") || return 1
  [[ $current == "$old_sha" || $current == "$new_sha" ]] || return 1
  bounded_service stop || return 1
  service_stopped || return 1
  install_old || return 1
  bounded_service start || return 1
  local attempts=10
  [[ ${PORTAL_ROLLOUT_VM_TEST:-} != 1 ]] || attempts=2
  for ((i=0;i<attempts;i++)); do old_health && break; sleep 1; done
  old_health || return 1
  rm -f "$pending" "$proof"
  printf 'portal_rollout=restored_old_verified\n'
}
rollback_transaction() {
  state_ok || fail state_invalid
  [[ -f $pending ]] || { echo portal_rollout=no_pending; return 0; }
  lock_take || fail lock_busy
  [[ -f $pending ]] || { lock_drop; echo portal_rollout=no_pending; return 0; }
  if restore_locked; then lock_drop; return 0; fi
  echo 'portal_rollout_error=rollback_unverified_pending_retained' >&2
  lock_drop
  return 1
}
preflight() {
  (( EUID == 0 )) || [[ ${PORTAL_ROLLOUT_VM_TEST:-} == 1 ]] || fail root_required
  [[ $new_asset_sha =~ ^[0-9a-f]{64}$ ]] || fail new_asset_hash_unpinned
  [[ $0 == /* ]] || fail absolute_script_path_required
  state_ok || fail state_invalid
  [[ ! -e $pending && ! -e $state/committed && ! -e $state/candidate.next ]] || fail prior_transaction
  [[ -f $installed && ! -L $installed && $(sha "$installed") == "$old_sha" ]] || fail old_binary_changed
  [[ -f $candidate && ! -L $candidate && $(sha "$candidate") == "$new_sha" ]] || fail candidate_hash
  backup_valid || fail persistent_backup_invalid
  old_health || fail old_service_or_both_hosts_unhealthy
  systemctl is-enabled --quiet "$watch_unit" || fail watchdog_not_enabled
  systemctl is-active --quiet "$watch_unit" || fail watchdog_not_active
  watch_alive || fail watchdog_not_ready
  # The drop-in invokes boot-rescue before the tenant's ExecStart on reboot.
  grep -Fqx "ExecStartPre=$0 boot-rescue" "$test_root/etc/systemd/system/$unit.service.d/90-portal-rollout-rescue.conf" || fail boot_rescue_hook_missing
  systemctl show --property=ExecStartPre --value "$unit" | grep -Fq "$0 boot-rescue" || fail boot_rescue_not_loaded
  systemctl show --property=ExecStart --value "$start_unit" | grep -Fq "$0 start-transaction" || fail start_unit_not_loaded
  systemctl show --property=ExecStart --value "$rollback_unit" | grep -Fq "$0 rollback-transaction" || fail rollback_unit_not_loaded
  local free old_kb new_kb
  free=$(df -Pk "$installed" | awk 'NR==2{print $4}')
  old_kb=$(du -k "$backup" | awk '{print $1}')
  new_kb=$(du -k "$candidate" | awk '{print $1}')
  num "$free" && num "$old_kb" && num "$new_kb" && (( free > old_kb + new_kb + 102400 )) || fail disk_margin_low
  echo portal_rollout=preflight_ok
}
start_cleanup() {
  local rc=$?
  trap - EXIT
  lock_drop
  (( rc == 0 )) || "$0" rollback || :
  exit "$rc"
}

case "$action" in
  prepare)
    (( EUID == 0 )) || [[ ${PORTAL_ROLLOUT_VM_TEST:-} == 1 ]] || fail root_required
    [[ ! -e $state ]] || fail previous_state
    [[ -f $installed && ! -L $installed && $(sha "$installed") == "$old_sha" ]] || fail old_binary_changed
    [[ -d $(dirname "$state") && ! -L $(dirname "$state") ]] || fail state_parent_invalid
    mkdir -m 0700 "$state" || fail state_create_failed
    state_ok || fail state_owner_mode
    bounded_copy 0600 "$installed" "$backup" || fail backup_copy_failed
    backup_valid || fail backup_hash
    echo portal_rollout=prepared_backup_verified
    ;;
  preflight) preflight ;;
  start)
    preflight
    systemctl start "$start_unit" || fail start_transaction_failed
    pending_valid || fail start_transaction_unverified
    echo portal_rollout=pending
    ;;
  start-transaction)
    [[ -n ${INVOCATION_ID:-} || ${PORTAL_ROLLOUT_VM_TEST:-} == 1 ]] || fail systemd_invocation_required
    preflight
    lock_take || fail lock_busy
    [[ ! -e $pending && ! -e $state/committed && $(sha "$installed") == "$old_sha" ]] || fail start_state_changed
    backup_valid && watch_alive || fail start_guard_changed
    if [[ ${PORTAL_ROLLOUT_VM_TEST:-} == 1 ]]; then txid=00000000-0000-4000-8000-000000000001
    else txid=$(cat /proc/sys/kernel/random/uuid); fi
    printf 'boot=%s\ntxid=%s\nold_sha=%s\nnew_sha=%s\n' "$(boot)" "$txid" "$old_sha" "$new_sha" | atomic_file "$pending" 0600
    # EXIT is armed immediately after pending. Signal handlers only exit.
    trap start_cleanup EXIT
    trap 'exit 1' HUP INT TERM
    printf '%s\n' "$(( $(uptime_s) + 180 ))" | atomic_file "$state/deadline" 0600
    watch_alive || fail watchdog_not_ready
    bounded_service stop || fail candidate_stop_old_failed
    service_stopped || fail old_process_still_running
    next=$installed.next.$$
    [[ ! -e $next && ! -L $next ]] || fail candidate_temp_exists
    bounded_copy 0755 "$candidate" "$next" || { rm -f "$next"; fail candidate_copy_failed; }
    [[ $(sha "$next") == "$new_sha" ]] || { rm -f "$next"; fail candidate_stage_hash; }
    bounded_publish "$next" "$installed" || fail candidate_publish_failed
    bounded_service start || fail candidate_start_failed
    attempts=15
    [[ ${PORTAL_ROLLOUT_VM_TEST:-} != 1 ]] || attempts=4
    for ((i=0;i<attempts;i++)); do new_health && break; sleep 1; done
    new_health || fail candidate_or_both_hosts_unhealthy
    watch_alive || fail watchdog_stopped
    lock_drop
    trap - EXIT HUP INT TERM
    printf 'portal_rollout=pending txid=%s\n' "$txid"
    ;;
  rollback)
    state_ok || fail state_invalid
    [[ -f $pending ]] || { echo portal_rollout=no_pending; exit 0; }
    systemctl start "$rollback_unit" || fail rollback_transaction_failed
    [[ ! -f $pending ]] || fail rollback_unverified
    echo portal_rollout=restored_old_verified
    ;;
  rollback-transaction)
    [[ -n ${INVOCATION_ID:-} || ${PORTAL_ROLLOUT_VM_TEST:-} == 1 ]] || fail systemd_invocation_required
    rollback_transaction
    ;;
  boot-rescue)
    [[ -e $state ]] || exit 0
    state_ok || fail state_invalid
    [[ -f $pending ]] || exit 0
    pending_valid || fail pending_invalid
    # Candidate and rollback starts on the original boot hold FD9 while
    # systemctl starts this unit. They need no rescue write and must not
    # recurse into the transaction lock from ExecStartPre.
    [[ $(field "$pending" boot) != "$(boot)" ]] || exit 0
    # A rollback transaction may have already restored old bytes while it
    # holds FD9 and starts the tenant. Exact old bytes need no rescue write.
    [[ $(sha "$installed") != "$old_sha" ]] || exit 0
    lock_take || fail lock_busy
    if ! pending_valid || ! backup_valid; then lock_drop; fail pending_or_backup_invalid; fi
    install_old || { lock_drop; fail boot_restore_failed; }
    printf 'boot=%s\nold_sha=%s\n' "$(boot)" "$old_sha" | atomic_file "$state/boot-restored" 0600
    lock_drop
    ;;
  watch)
    state_ok || fail state_invalid
    trap 'rm -f "$ready"' EXIT
    trap 'exit 1' HUP INT TERM
    printf '%s %s %s\n' "$(boot)" "$$" "$(starttime "$$")" | atomic_file "$ready" 0600
    while true; do
      if [[ -f $pending ]]; then
        if ! pending_valid; then echo 'portal_watch=pending_invalid_retry' >&2
        else
          deadline=$(cat "$state/deadline" 2>/dev/null) || deadline=0
          if [[ $(field "$pending" boot) != "$(boot)" ]] || ! num "$deadline" || (( $(uptime_s) >= deadline )); then
            "$0" rollback || echo 'portal_watch=rollback_retry' >&2
          fi
        fi
      fi
      sleep 2
    done
    ;;
  commit)
    state_ok && pending_valid || fail no_valid_pending
    lock_take || fail lock_busy
    [[ $(field "$pending" boot) == "$(boot)" ]] || fail pending_boot_changed
    deadline=$(cat "$state/deadline"); num "$deadline" && (( $(uptime_s) < deadline )) || fail deadline_expired
    watch_alive || fail watchdog_not_alive
    [[ $(sha "$installed") == "$new_sha" ]] && new_health || fail candidate_health_failed
    owner600 "$proof" || fail external_proof_missing
    for line in "boot=$(boot)" "txid=$(field "$pending" txid)" "new_sha=$new_sha" \
      "new_asset_sha=$new_asset_sha" 'public_console=ok' 'hub_standby_state=ok'; do
      grep -Fqx "$line" "$proof" || fail external_proof_invalid
    done
    if [[ ${PORTAL_ROLLOUT_VM_TEST:-} == 1 && -f $test_root/run/fail-before-commit-rename ]]; then fail injected_commit_boundary; fi
    # Same-filesystem rename is the single authoritative commit boundary.
    bounded_publish "$pending" "$state/committed" || fail commit_rename_failed
    rm -f "$proof"
    lock_drop
    echo portal_rollout=committed_backup_retained
    ;;
  status)
    printf 'pending=%s\n' "$([[ -f $pending ]] && echo yes || echo no)"
    printf 'committed=%s\n' "$([[ -f $state/committed ]] && echo yes || echo no)"
    printf 'backup_valid=%s\n' "$(backup_valid && echo yes || echo no)"
    ;;
  verify-old)
    [[ $(sha "$installed") == "$old_sha" ]] && old_health || fail old_health_failed
    echo portal_rollout=old_healthy
    ;;
  verify-new)
    [[ $(sha "$installed") == "$new_sha" ]] && new_health || fail new_health_failed
    echo portal_rollout=new_healthy
    ;;
  *) fail usage_prepare_preflight_start_start-transaction_watch_rollback_rollback-transaction_boot-rescue_commit_verify_status ;;
esac

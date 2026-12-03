#!/usr/bin/env bash
# Run only inside a disposable Ubuntu GitHub Actions VM as root.
set -euo pipefail
script=$(realpath "${1:?rollout script path required}")
[[ $EUID == 0 && -d /run/systemd/system && -n ${GITHUB_ACTIONS:-} ]] || { echo 'disposable_github_systemd_required' >&2; exit 1; }
root=$(mktemp -d /tmp/wantastic-portal-systemd.XXXXXX)
unit_dir=/etc/systemd/system
units=(wantastic-tenant.service wantastic-tenant-portal-rollout-watch.service wantastic-tenant-portal-rollout-start.service wantastic-tenant-portal-rollout-rollback.service)
trap 'rm -rf "$root"' EXIT
for unit in "${units[@]}"; do
  [[ ! -e $unit_dir/$unit && ! -L $unit_dir/$unit && ! -e $unit_dir/$unit.d && ! -L $unit_dir/$unit.d ]] || {
    echo "foreign_unit_path=$unit" >&2; exit 1;
  }
  if systemctl list-unit-files "$unit" --no-legend 2>/dev/null | grep -Fq "$unit"; then
    echo "foreign_unit_registered=$unit" >&2; exit 1
  fi
done
cleanup() {
  local rc=$?
  set +e
  if ((rc != 0)); then
    printf 'fixture_installed_sha='; sha256sum "$root/opt/wantastic/bin/wantastic-tenant" 2>/dev/null | awk '{print $1}'
    printf 'fixture_active_sha='; cat "$root/run/active-sha" 2>/dev/null || :
    printf 'fixture_pending='; test -f "$root/opt/wantastic/rollouts/portal-standby-20261203/pending" && echo yes || echo no
    systemctl --no-pager --full status "${units[@]}" 2>&1 | tail -80
    journalctl --no-pager -n 80 -u wantastic-tenant -u wantastic-tenant-portal-rollout-watch \
      -u wantastic-tenant-portal-rollout-start -u wantastic-tenant-portal-rollout-rollback 2>&1 | tail -100
  fi
  systemctl stop wantastic-tenant-portal-rollout-watch wantastic-tenant-portal-rollout-start wantastic-tenant-portal-rollout-rollback wantastic-tenant >/dev/null 2>&1
  systemctl disable wantastic-tenant-portal-rollout-watch >/dev/null 2>&1
  for unit in "${units[@]}"; do rm -f "$unit_dir/$unit"; rm -rf "$unit_dir/$unit.d"; done
  systemctl daemon-reload >/dev/null 2>&1
  rm -rf "$root"
}
trap cleanup EXIT
mkdir -p "$root/opt/wantastic/bin" "$root/opt/wantastic/stage" "$root/opt/wantastic/rollouts" \
  "$root/etc/systemd/system/wantastic-tenant.service.d" "$root/mock" "$root/run"
touch "$root/vm-test-authorized"
printf 'ci-old-binary' > "$root/opt/wantastic/bin/wantastic-tenant"
printf 'ci-new-binary' > "$root/opt/wantastic/stage/portal-standby-candidate"
old=$(sha256sum "$root/opt/wantastic/bin/wantastic-tenant" | awk '{print $1}')
new=$(sha256sum "$root/opt/wantastic/stage/portal-standby-candidate" | awk '{print $1}')
old_asset=$(printf 'old-js' | sha256sum | awk '{print $1}')
new_asset=$(printf 'new-js' | sha256sum | awk '{print $1}')
printf ci-boot-one > "$root/run/boot-id"
cat > "$root/mock/curl" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
url=${*: -1}
case "$url" in
  */assets/Devices-BrYL2doa.js) printf 'old-js';;
  */assets/Devices-BgDTZs6X.js) printf 'new-js';;
  */assets/index-old.js) printf 'route Devices-BrYL2doa.js';;
  */assets/index-new.js) printf 'route Devices-BgDTZs6X.js';;
  http://127.0.0.1:8001/)
    if [[ $(cat "$PORTAL_ROLLOUT_TEST_ROOT/run/active-sha") == "$PORTAL_ROLLOUT_TEST_OLD_SHA" ]]; then
      printf '<title>Wantastic Console</title><script src="/assets/index-old.js"></script>'
    else
      printf '<title>Wantastic Console</title><script src="/assets/index-new.js"></script>'
    fi;;
  *) exit 22;;
esac
MOCK
cat > "$root/mock/install" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
target=${*: -1}
if [[ -f $PORTAL_ROLLOUT_TEST_ROOT/run/slow-copy && $target == *.next.* ]]; then
  touch "$PORTAL_ROLLOUT_TEST_ROOT/run/copy-started"
  while [[ ! -f $PORTAL_ROLLOUT_TEST_ROOT/run/release-copy ]]; do sleep .1; done
  touch "$PORTAL_ROLLOUT_TEST_ROOT/run/copy-completed"
fi
exec /usr/bin/install "$@"
MOCK
cat > "$root/mock/fake-tenant" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
sha256sum "$PORTAL_ROLLOUT_TEST_ROOT/opt/wantastic/bin/wantastic-tenant" | awk '{print $1}' > "$PORTAL_ROLLOUT_TEST_ROOT/run/active-sha"
exec /usr/bin/sleep infinity
MOCK
chmod 700 "$root/mock"/*
cat > "$root/env" <<EOF
PORTAL_ROLLOUT_VM_TEST=1
PORTAL_ROLLOUT_TEST_ROOT=$root
PORTAL_ROLLOUT_TEST_SCRIPT=$script
PORTAL_ROLLOUT_TEST_OLD_SHA=$old
PORTAL_ROLLOUT_TEST_NEW_SHA=$new
PORTAL_ROLLOUT_TEST_OLD_ASSET_SHA=$old_asset
PORTAL_ROLLOUT_TEST_NEW_ASSET_SHA=$new_asset
PORTAL_ROLLOUT_TEST_COPY_TIMEOUT=30
PATH=$root/mock:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
EOF
chmod 600 "$root/env"
cat > "$unit_dir/wantastic-tenant.service" <<EOF
[Unit]
Description=Disposable Wantastic portal fixture
[Service]
Type=simple
EnvironmentFile=$root/env
ExecStart=$root/mock/fake-tenant
KillMode=control-group
EOF
for kind in watch start rollback; do
  unit=wantastic-tenant-portal-rollout-$kind.service
  sed "s|@ABSOLUTE_ROLLOUT_SCRIPT@|$script|g" "$(dirname "$script")/t2-console-standby-portal-$kind.service.in" > "$unit_dir/$unit"
  mkdir -p "$unit_dir/$unit.d"
  printf '[Service]\nEnvironmentFile=%s/env\n' "$root" > "$unit_dir/$unit.d/90-ci-env.conf"
done
mkdir -p "$unit_dir/wantastic-tenant.service.d"
printf '[Service]\nExecStartPre=\nExecStartPre=/bin/true\n' > "$unit_dir/wantastic-tenant.service.d/runtime.conf"
sed "s|@ABSOLUTE_ROLLOUT_SCRIPT@|$script|g" "$(dirname "$script")/t2-console-standby-portal-rescue.conf.in" > "$unit_dir/wantastic-tenant.service.d/zz-portal-rollout-rescue.conf"
cp "$unit_dir/wantastic-tenant.service.d/zz-portal-rollout-rescue.conf" "$root/etc/systemd/system/wantastic-tenant.service.d/zz-portal-rollout-rescue.conf"
systemctl daemon-reload
systemctl enable wantastic-tenant-portal-rollout-watch >/dev/null
export PORTAL_ROLLOUT_VM_TEST=1 PORTAL_ROLLOUT_TEST_ROOT="$root" PORTAL_ROLLOUT_TEST_SCRIPT="$script"
export PORTAL_ROLLOUT_TEST_OLD_SHA="$old" PORTAL_ROLLOUT_TEST_NEW_SHA="$new"
export PORTAL_ROLLOUT_TEST_OLD_ASSET_SHA="$old_asset" PORTAL_ROLLOUT_TEST_NEW_ASSET_SHA="$new_asset"
export PORTAL_ROLLOUT_TEST_COPY_TIMEOUT=30 PATH="$root/mock:$PATH"
state=$root/opt/wantastic/rollouts/portal-standby-20261203
wait_for() {
  local i
  for ((i=0;i<100;i++)); do "$@" && return 0; sleep .2; done
  return 1
}
old_restored() {
  [[ ! -f $state/pending && $(sha256sum "$root/opt/wantastic/bin/wantastic-tenant" | awk '{print $1}') == "$old" ]] &&
    bash "$script" verify-old >/dev/null
}
reset_fixture() {
  systemctl stop wantastic-tenant-portal-rollout-watch wantastic-tenant >/dev/null 2>&1 || :
  systemctl reset-failed "${units[@]}" >/dev/null 2>&1 || :
  rm -rf "$state" "$root/run/slow-copy" "$root/run/release-copy" "$root/run/copy-started" "$root/run/copy-completed"
  printf 'ci-old-binary' > "$root/opt/wantastic/bin/wantastic-tenant"
  bash "$script" prepare >/dev/null
  systemctl start wantastic-tenant
  systemctl start wantastic-tenant-portal-rollout-watch
  wait_for test -f "$state/watch.ready"
  bash "$script" preflight >/dev/null
}

# Normal autonomous rollback verifies old process and both Host assets.
reset_fixture
bash "$script" start >/dev/null
bash "$script" verify-new >/dev/null
printf '0\n' > "$state/deadline"
wait_for old_restored || { echo normal_rollback_failed >&2; exit 1; }
echo systemd_normal_watchdog_rollback=passed

# Kill only the transaction main while install waits. systemd must drain the
# full cgroup before watchdog may acquire flock. Releasing it later must not
# publish candidate bytes or overlap the old restore.
reset_fixture
touch "$root/run/slow-copy"
systemctl start wantastic-tenant-portal-rollout-start > "$root/start-client.log" 2>&1 & caller=$!
wait_for test -f "$root/run/copy-started"
control=$(systemctl show --property=MainPID --value wantastic-tenant-portal-rollout-start)
[[ $control =~ ^[1-9][0-9]*$ && -r /proc/$control/cmdline ]] || { echo no_transaction_pid >&2; exit 1; }
cmdline=$(tr '\0' ' ' < "/proc/$control/cmdline")
[[ $cmdline == *"$script start-transaction"* ]] || { echo foreign_transaction_pid >&2; exit 1; }
kill -KILL "$control"
wait "$caller" 2>/dev/null || :
touch "$root/run/release-copy"
sleep 1
[[ ! -f $root/run/copy-completed ]] || { echo orphan_mutator_survived >&2; exit 1; }
printf '0\n' > "$state/deadline"
wait_for old_restored || { echo sigkill_rollback_failed >&2; exit 1; }
echo systemd_sigkill_orphan_drained=passed

# Losing the initiating shell must not kill the systemd-owned transaction.
reset_fixture
touch "$root/run/slow-copy"
systemctl start wantastic-tenant-portal-rollout-start > "$root/ssh-client.log" 2>&1 & caller=$!
wait_for test -f "$root/run/copy-started"
kill -KILL "$caller" 2>/dev/null || :
wait "$caller" 2>/dev/null || :
touch "$root/run/release-copy"
wait_for test -f "$state/pending"
wait_for bash "$script" verify-new >/dev/null
printf '0\n' > "$state/deadline"
wait_for old_restored || { echo caller_loss_rollback_failed >&2; exit 1; }
echo systemd_caller_loss_survived=passed

# Reboot-order simulation: new boot ID, tenant stopped, ExecStartPre restores
# old bytes before fake-tenant ExecStart, then watchdog finishes health proof.
reset_fixture
bash "$script" start >/dev/null
systemctl stop wantastic-tenant-portal-rollout-watch wantastic-tenant
printf ci-boot-two > "$root/run/boot-id"
systemctl start wantastic-tenant
[[ $(sha256sum "$root/opt/wantastic/bin/wantastic-tenant" | awk '{print $1}') == "$old" ]] || { echo execstartpre_restore_failed >&2; exit 1; }
systemctl start wantastic-tenant-portal-rollout-watch
wait_for old_restored || { echo reboot_watchdog_verify_failed >&2; exit 1; }
echo systemd_boot_rescue_order=passed

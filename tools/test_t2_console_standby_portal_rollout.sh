#!/bin/bash
set -euo pipefail
script=$(realpath "${1:-tools/t2-console-standby-portal-rollout.sh}")
root=$(mktemp -d /tmp/portal-rollout-vm.XXXXXX)
watch_pid=
cleanup() { [[ -z $watch_pid ]] || { kill "$watch_pid" 2>/dev/null || :; wait "$watch_pid" 2>/dev/null || :; }; rm -rf "$root"; }
trap cleanup EXIT
mkdir -p "$root/opt/wantastic/bin" "$root/opt/wantastic/stage" "$root/opt/wantastic/rollouts" \
  "$root/etc/systemd/system/wantastic-tenant.service.d" "$root/mock" "$root/run"
touch "$root/vm-test-authorized"
printf vm-boot-id > "$root/run/boot-id"
printf old-binary > "$root/opt/wantastic/bin/wantastic-tenant"
printf new-binary > "$root/opt/wantastic/stage/portal-standby-candidate"
old=$(sha256sum "$root/opt/wantastic/bin/wantastic-tenant" | awk '{print $1}')
new=$(sha256sum "$root/opt/wantastic/stage/portal-standby-candidate" | awk '{print $1}')
old_asset=$(printf old-js | sha256sum | awk '{print $1}')
new_asset=$(printf new-js | sha256sum | awk '{print $1}')
printf '%s\n' "$old" > "$root/run/active-sha"
printf active > "$root/run/tenant-state"
printf 'ExecStartPre=%s boot-rescue\n' "$script" > "$root/etc/systemd/system/wantastic-tenant.service.d/zz-portal-rollout-rescue.conf"
cat > "$root/mock/systemctl" <<'MOCK'
#!/bin/bash
set -eu
case "$1:$2" in
  is-enabled:--quiet|is-active:--quiet)
    if [[ $3 == wantastic-tenant-portal-rollout-watch ]]; then exit 0; fi
    [[ $(cat "$PORTAL_ROLLOUT_TEST_ROOT/run/tenant-state") == active ]];;
  show:--property=ExecStartPre) printf 'ExecStartPre=%s boot-rescue\n' "$PORTAL_ROLLOUT_TEST_SCRIPT";;
  show:--property=ExecStart)
    case "$4" in
      wantastic-tenant-portal-rollout-start) printf 'ExecStart=%s start-transaction\n' "$PORTAL_ROLLOUT_TEST_SCRIPT";;
      wantastic-tenant-portal-rollout-rollback) printf 'ExecStart=%s rollback-transaction\n' "$PORTAL_ROLLOUT_TEST_SCRIPT";;
      *) exit 2;;
    esac;;
  show:--property=ActiveState) cat "$PORTAL_ROLLOUT_TEST_ROOT/run/tenant-state";;
  show:--property=MainPID) [[ $(cat "$PORTAL_ROLLOUT_TEST_ROOT/run/tenant-state") == active ]] && echo 10 || echo 0;;
  stop:wantastic-tenant)
    [[ ! -f "$PORTAL_ROLLOUT_TEST_ROOT/run/stop-fail" ]] || exit 1
    printf inactive > "$PORTAL_ROLLOUT_TEST_ROOT/run/tenant-state";;
  start:wantastic-tenant)
    [[ ! -f "$PORTAL_ROLLOUT_TEST_ROOT/run/start-fail" ]] || exit 1
    sha256sum "$PORTAL_ROLLOUT_TEST_ROOT/opt/wantastic/bin/wantastic-tenant" | awk '{print $1}' > "$PORTAL_ROLLOUT_TEST_ROOT/run/active-sha"
    printf active > "$PORTAL_ROLLOUT_TEST_ROOT/run/tenant-state";;
  start:wantastic-tenant-portal-rollout-start) exec bash "$PORTAL_ROLLOUT_TEST_SCRIPT" start-transaction;;
  start:wantastic-tenant-portal-rollout-rollback) exec bash "$PORTAL_ROLLOUT_TEST_SCRIPT" rollback-transaction;;
  *) echo "unexpected systemctl $*" >&2; exit 2;;
esac
MOCK
cat > "$root/mock/curl" <<'MOCK'
#!/bin/bash
set -eu
url=${*: -1}
case "$url" in
  */assets/Devices-BrYL2doa.js|*/assets/Devices-BgDTZs6X.js)
    if [[ -f $PORTAL_ROLLOUT_TEST_ROOT/run/asset-fail ]]; then printf partial; exit 22; fi
    case "$url" in *BrYL2doa*) printf old-js;; *) printf new-js;; esac;;
  */assets/index-old.js) printf 'route Devices-BrYL2doa.js';;
  */assets/index-new.js) printf 'route Devices-BgDTZs6X.js';;
  http://127.0.0.1:8001/)
    if [[ -f $PORTAL_ROLLOUT_TEST_ROOT/run/stale-html || $(cat "$PORTAL_ROLLOUT_TEST_ROOT/run/active-sha") == "$PORTAL_ROLLOUT_TEST_OLD_SHA" ]]; then
      printf '<title>Wantastic Console</title><script src="/assets/index-old.js"></script>'
    else printf '<title>Wantastic Console</title><script src="/assets/index-new.js"></script>'; fi;;
  *) exit 22;;
esac
MOCK
cat > "$root/mock/install" <<'MOCK'
#!/bin/bash
set -eu
target=${*: -1}
if [[ -f $PORTAL_ROLLOUT_TEST_ROOT/run/fail-copy && $target == *.next.* ]]; then
  printf partial > "$target"
  exit 1
fi
exec /usr/bin/install "$@"
MOCK
cat > "$root/mock/flock" <<'MOCK'
#!/usr/bin/env python3
import fcntl, sys, time
args=sys.argv[1:]
fd=int(args[-1]); op=fcntl.LOCK_UN if '-u' in args else fcntl.LOCK_EX
if '-u' in args: fcntl.flock(fd, op); sys.exit(0)
limit=time.monotonic()+2
while True:
    try: fcntl.flock(fd, op|fcntl.LOCK_NB); sys.exit(0)
    except BlockingIOError:
        if time.monotonic()>=limit: sys.exit(1)
        time.sleep(.05)
MOCK
chmod 700 "$root/mock"/*
export PORTAL_ROLLOUT_TEST_ROOT="$root" PORTAL_ROLLOUT_VM_TEST=1 PORTAL_ROLLOUT_TEST_SCRIPT="$script"
export PORTAL_ROLLOUT_TEST_OLD_SHA="$old" PORTAL_ROLLOUT_TEST_NEW_SHA="$new"
export PORTAL_ROLLOUT_TEST_OLD_ASSET_SHA="$old_asset" PORTAL_ROLLOUT_TEST_NEW_ASSET_SHA="$new_asset"
export PATH="$root/mock:$PATH"

bash "$script" prepare > "$root/prepare1.log" 2>&1 & prepare1=$!
bash "$script" prepare > "$root/prepare2.log" 2>&1 & prepare2=$!
ok=0
wait "$prepare1" && ((ok+=1)) || :
wait "$prepare2" && ((ok+=1)) || :
[[ $ok == 1 ]] || { echo concurrent_prepare_not_exclusive >&2; exit 1; }
echo portal_rollout_concurrent_prepare=passed
bash "$script" watch > "$root/watch.log" 2>&1 & watch_pid=$!
i=0; while [[ ! -f $root/opt/wantastic/rollouts/portal-standby-20261203/watch.ready && $i -lt 30 ]]; do sleep 0.1; ((i+=1)); done
[[ -f $root/opt/wantastic/rollouts/portal-standby-20261203/watch.ready ]]
bash "$script" preflight >/dev/null
bash "$script" start > "$root/start.log"
state=$root/opt/wantastic/rollouts/portal-standby-20261203
[[ $(sha256sum "$root/opt/wantastic/bin/wantastic-tenant" | awk '{print $1}') == "$new" ]]
[[ -f $state/pending ]]
printf 'boot=%s\ntxid=stale\nnew_sha=%s\nnew_asset_sha=%s\npublic_console=ok\nhub_standby_state=ok\n' \
  vm-boot-id "$new" "$new_asset" > "$state/external.ok"
chmod 600 "$state/external.ok"
if bash "$script" commit > "$root/commit.log" 2>&1; then echo stale_proof_accepted >&2; exit 1; fi
[[ -f $state/pending ]]
txid=$(sed -n 's/^txid=//p' "$state/pending")
printf 'boot=%s\ntxid=%s\nnew_sha=%s\nnew_asset_sha=%s\npublic_console=ok\nhub_standby_state=ok\n' \
  vm-boot-id "$txid" "$new" "$new_asset" > "$state/external.ok"
chmod 600 "$state/external.ok"
touch "$root/run/fail-before-commit-rename"
if bash "$script" commit > "$root/commit-boundary.log" 2>&1; then echo commit_boundary_failure_accepted >&2; exit 1; fi
[[ -f $state/pending && ! -e $state/committed ]]
rm "$root/run/fail-before-commit-rename"
bash "$script" commit >/dev/null
[[ ! -f $state/pending && -f $state/committed ]]
echo portal_rollout_commit_and_stale_proof=passed

reset_trial() {
  kill "$watch_pid" 2>/dev/null || :; wait "$watch_pid" 2>/dev/null || :; watch_pid=
  rm -rf "$state"
  printf old-binary > "$root/opt/wantastic/bin/wantastic-tenant"
  printf '%s\n' "$old" > "$root/run/active-sha"
  printf active > "$root/run/tenant-state"
  rm -f "$root/run/fail-copy" "$root/run/stale-html" "$root/run/start-fail" "$root/run/stop-fail" "$root/run/asset-fail"
  bash "$script" prepare >/dev/null
  bash "$script" watch > "$root/watch.log" 2>&1 & watch_pid=$!
  i=0; while [[ ! -f $state/watch.ready && $i -lt 30 ]]; do sleep 0.1; ((i+=1)); done
  [[ -f $state/watch.ready ]]
}

reset_trial
touch "$root/run/fail-copy"
if bash "$script" start > "$root/copy-fail.log" 2>&1; then echo partial_copy_accepted >&2; exit 1; fi
[[ ! -f $state/pending && $(sha256sum "$root/opt/wantastic/bin/wantastic-tenant" | awk '{print $1}') == "$old" ]]
[[ -z $(find "$root/opt/wantastic/bin" -name '*.next.*' -print) ]]
echo portal_rollout_partial_copy_rollback=passed

reset_trial
touch "$root/run/stale-html"
if bash "$script" start > "$root/stale-html.log" 2>&1; then echo stale_entry_html_accepted >&2; exit 1; fi
[[ ! -f $state/pending && $(sha256sum "$root/opt/wantastic/bin/wantastic-tenant" | awk '{print $1}') == "$old" ]]
echo portal_rollout_stale_html_rejected=passed

reset_trial
touch "$root/run/start-fail"
if bash "$script" start > "$root/start-fail.log" 2>&1; then echo service_start_failure_accepted >&2; exit 1; fi
[[ -f $state/pending ]]
rm "$root/run/start-fail"
printf '%s\n' "$(( $(date +%s) - 1 ))" > "$state/deadline"
i=0; while [[ -f $state/pending && $i -lt 50 ]]; do sleep 0.1; ((i+=1)); done
[[ ! -f $state/pending && $(sha256sum "$root/opt/wantastic/bin/wantastic-tenant" | awk '{print $1}') == "$old" ]]
echo portal_rollout_watchdog_retry_restored=passed

reset_trial
bash "$script" start >/dev/null
printf 'boot=previous-boot\ntxid=%s\nold_sha=%s\nnew_sha=%s\n' "$txid" "$old" "$new" > "$state/pending"
chmod 600 "$state/pending"
systemctl stop wantastic-tenant
bash "$script" boot-rescue
[[ $(sha256sum "$root/opt/wantastic/bin/wantastic-tenant" | awk '{print $1}') == "$old" ]]
i=0; while [[ -f $state/pending && $i -lt 50 ]]; do sleep 0.1; ((i+=1)); done
[[ ! -f $state/pending ]]
echo portal_rollout_reboot_rescue=passed

reset_trial
bash "$script" start >/dev/null
touch "$root/run/asset-fail"
if bash "$script" rollback > "$root/asset-retry1.log" 2>&1; then echo partial_asset_health_accepted >&2; exit 1; fi
if bash "$script" rollback > "$root/asset-retry2.log" 2>&1; then echo partial_asset_health_accepted >&2; exit 1; fi
[[ -f $state/pending ]]
[[ -z $(find "$state" -name 'asset.*' -print) ]]
rm "$root/run/asset-fail"
bash "$script" rollback >/dev/null
[[ ! -f $state/pending ]]
echo portal_rollout_partial_asset_retry_no_leak=passed

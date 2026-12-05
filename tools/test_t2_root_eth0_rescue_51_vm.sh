#!/bin/sh
# Disposable OpenWrt/QEMU only. Real procd; mock iptables/ip/netstat/sh.
# Supply the exact actor and init files, plus a root:root 0600 sentinel at
# /tmp/wmesh-disposable-vm-authorized containing the established VM phrase.
set -eu
actor_source=${1:?actor path}
init_source=${2:?init path}
actor_sha=fc720a8092382ccfa32cdcf8c14b398f3241ecd1e72ad9a5255f7ca15ea49549
init_sha=23b1e8ad9fcfc1231ddea51a95a2384045932f94341281e039d188738946cfea
sentinel=/tmp/wmesh-disposable-vm-authorized
[ "$(id -u)" = 0 ] && grep -qi openwrt /etc/os-release &&
[ -f "$sentinel" ] && [ ! -L "$sentinel" ] &&
[ "$(stat -c '%u:%a' "$sentinel")" = 0:600 ] &&
[ "$(cat "$sentinel")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] || {
  echo disposable_openwrt_vm_sentinel_required >&2; exit 1;
}
[ ! -e /sys/class/net/wmbhsta0 ] && [ ! -e /sys/class/net/wmbhsta1 ] &&
[ ! -e /sys/class/net/eth5 ] &&
{ cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null |
  tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; } &&
ls /sys/bus/virtio/devices/virtio* >/dev/null 2>&1 || {
  echo virtual_hardware_not_verified >&2; exit 1;
}
[ "$(sha256sum "$actor_source" | awk '{print $1}')" = "$actor_sha" ] &&
[ "$(sha256sum "$init_source" | awk '{print $1}')" = "$init_sha" ] || {
  echo source_hash_changed >&2; exit 1;
}
stage=/tmp/wmesh-root-eth0-rescue-51
state=/tmp/run/wmesh-root-eth0-rescue-51
service=wmesh-root-eth0-rescue-51-watch
actor=$stage/trial.sh
init=$stage/$service
mock=$stage/mock
[ ! -e "$stage" ] && [ ! -e "$state" ] &&
[ "$(ubus -S call service list '{"name":"wmesh-root-eth0-rescue-51-watch"}')" = '{}' ] || {
  echo fixture_collision >&2; exit 1;
}
mkdir -m 0700 "$stage"
mkdir -m 0700 "$mock"
cp "$actor_source" "$actor"
base=$mock/base
cat > "$base" <<'CHAIN'
-N zone_wan_input
-A zone_wan_input -m comment --comment "!fw3: Custom wan input rule chain" -j input_wan_rule
-A zone_wan_input -s 192.168.24.252/32 -d 192.168.24.250/32 -p tcp -m tcp --dport 22 -m comment --comment "!fw3: wmesh_relay_underlay_ssh" -j ACCEPT
-A zone_wan_input -m conntrack --ctstate DNAT -m comment --comment "!fw3: Accept port redirections" -j ACCEPT
-A zone_wan_input -j MINIUPNPD
-A zone_wan_input -m comment --comment "!fw3" -j zone_wan_src_REJECT
CHAIN
[ "$(sha256sum "$base" | awk '{print $1}')" = aba97dfe56085b3c94cb3a2e269708a123810dd8089d860799b6da4558648eae ] || exit 1
cat > "$mock/iptables" <<'MOCK'
#!/bin/sh
set -eu
f=${RESCUE_VM_MOCK:?}
[ "$1" = -w ] && [ "$2" = 2 ] || exit 2
shift 2
case "$*" in
'-S zone_wan_input')
  sed -n '1,2p' "$f/base"
  [ ! -f "$f/rule-live" ] || cat "$f/rule-live"
  sed -n '3,$p' "$f/base";;
'-C zone_wan_input '*)
  [ -f "$f/rule-live" ] && [ "$(cat "$f/rule-live")" = "-A zone_wan_input ${*#-C zone_wan_input }" ];;
'-I zone_wan_input 2 '*)
  if [ -f "$f/delay-insert" ]; then
    : > "$f/insert-entered"
    trap '' TERM
    sleep 8
  fi
  printf '%s\n' "-A zone_wan_input ${*#-I zone_wan_input 2 }" > "$f/rule-live";;
'-D zone_wan_input '*)
  [ -f "$f/rule-live" ] && [ "$(cat "$f/rule-live")" = "-A zone_wan_input ${*#-D zone_wan_input }" ] || exit 1
  if [ -f "$f/hang-delete-once" ]; then
    rm "$f/hang-delete-once"
    : > "$f/delete-entered"
    trap '' TERM
    while :; do sleep 1; done
  fi
  rm "$f/rule-live";;
'-S INPUT') echo '-A INPUT -i eth0 -m comment --comment "!fw3" -j zone_wan_input';;
*) exit 2;;
esac
MOCK
cat > "$mock/ip" <<'MOCK'
#!/bin/sh
case "$*" in
'-4 -o addr show dev eth0') echo '3: eth0 inet 192.168.24.250/24 scope global eth0';;
'-4 route get 192.168.24.245 from 192.168.24.250') echo '192.168.24.245 from 192.168.24.250 dev eth0';;
'neigh show 192.168.24.245 dev eth0') echo '192.168.24.245 lladdr 00:03:7f:ba:db:af REACHABLE';;
*) exit 2;;
esac
MOCK
cat > "$mock/netstat" <<'MOCK'
#!/bin/sh
echo 'tcp 0 0 0.0.0.0:22001 0.0.0.0:* LISTEN'
MOCK
cat > "$mock/flock" <<'MOCK'
#!/bin/sh
f=${RESCUE_VM_MOCK:?}
if [ "$1" = -n ] && [ "$2" = 8 ]; then
  /usr/bin/flock "$@" && exit 0
  [ ! -f "$f/expect-contention" ] || : > "$f/flock-contention"
  exit 1
fi
exec /usr/bin/flock "$@"
MOCK
cat > "$mock/sh" <<'MOCK'
#!/bin/sh
f=${RESCUE_VM_MOCK:?}
case " $* " in
*' -I zone_wan_input 2 '*)
  if [ -f "$f/block-before-receipt" ]; then
    : > "$f/before-receipt-entered"
    trap '' TERM
    while [ ! -f "$f/release-before-receipt" ]; do sleep 1; done
  fi;;
esac
exec /bin/sh "$@"
MOCK
chmod 700 "$mock/iptables" "$mock/ip" "$mock/netstat" "$mock/flock" "$mock/sh"
awk -v mock="$mock" '{print} /procd_set_param command / {
  print "  procd_set_param env PATH=" mock ":/usr/sbin:/usr/bin:/sbin:/bin RESCUE_VM_MOCK=" mock
}' "$init_source" > "$init"
chmod 755 "$actor" "$init"
export PATH="$mock:/usr/sbin:/usr/bin:/sbin:/bin" RESCUE_VM_MOCK="$mock"
boot=$(cat /proc/sys/kernel/random/boot_id)
uptime_s() { awk '{split($1,a,"."); print a[1]}' /proc/uptime; }
service_absent() { [ "$(ubus -S call service list '{"name":"wmesh-root-eth0-rescue-51-watch"}' 2>/dev/null)" = '{}' ]; }
same_proc() {
  [ "$(awk '{print $22}' "/proc/$1/stat" 2>/dev/null || :)" = "$2" ] &&
  case "$(awk '{print $3}' "/proc/$1/stat" 2>/dev/null || :)" in Z|X|'') return 1;; *) return 0;; esac
}
wait_for() {
  i=0
  until "$1"; do
    i=$((i+1))
    if [ "$i" -ge 150 ]; then
      echo "timeout_$1" >&2
      ls -la "$state" "$mock" 2>&1 | tail -24 >&2 || :
      ubus -S call service list '{"name":"wmesh-root-eth0-rescue-51-watch"}' 2>&1 | head -4 >&2 || :
      logread 2>/dev/null | tail -18 >&2 || :
      command -v flock >&2 || :
      iptables -w 2 -S zone_wan_input | sha256sum >&2 || :
      sed '/^case "$action" in$/,$d' "$actor" > "$mock/functions.sh"
      (
        . "$mock/functions.sh"
        set +e
        owned; echo "diag_owned=$?" >&2
        rule_state; echo "diag_rule_state_rc=$?" >&2
        chain_baseline; echo "diag_chain_baseline_rc=$?" >&2
        exec 8> "$state/tx.lock"
        flock -n 8; echo "diag_flock_rc=$?" >&2
        flock -u 8
      ) >&2 || :
      exit 1
    fi
    sleep 0.1
  done
}
ready() {
  [ -f "$state/watch.ready" ] || return 1
  read -r b p s < "$state/watch.ready" || return 1
  [ "$b" = "$boot" ] && same_proc "$p" "$s"
}
new_ready() {
  ready || return 1
  read -r b p s < "$state/watch.ready" || return 1
  [ "$p:$s" != "$old_pid:$old_start" ]
}
stopped() { [ -f "$state/stopped" ] && [ ! -f "$state/quarantined" ] && [ ! -f "$mock/rule-live" ]; }
quarantined() { [ -f "$state/quarantined" ] && [ ! -f "$state/stopped" ]; }
open_lock_held() { [ -f "$mock/open-lock-held" ]; }
flock_contended() { [ -f "$mock/flock-contention" ]; }
before_receipt_entered() { [ -f "$mock/before-receipt-entered" ] && [ ! -f "$state/insert.pid" ]; }
delete_entered() { [ -f "$mock/delete-entered" ]; }
reset_state() {
  [ ! -e "$state" ] || exit 1
  mkdir -m 0700 "$state"
  printf '%s\n' "$boot" > "$state/boot"
  printf '%s\n' "$(( $(uptime_s) + 25 ))" > "$state/arm.deadline"
  printf '%s\n' "$(( $(uptime_s) + 4 ))" > "$state/deadline"
}
seed_owned_rule() {
  cat > "$mock/rule-live" <<'RULE'
-A zone_wan_input -i eth0 -s 192.168.24.245/32 -m mac --mac-source 00:03:7f:ba:db:af -d 192.168.24.250/32 -p tcp --dport 22001 -m conntrack --ctstate NEW -m comment --comment wmesh-root-eth0-rescue-51-20261205 -j ACCEPT
RULE
  : > "$state/insert.intent"
  printf '%s\n' '999999 1' > "$state/insert.pid"
}
stop_service() {
  "$init" stop
  wait_for service_absent
  if [ -f "$state/watch.ready" ]; then
    read -r b p s < "$state/watch.ready"
    i=0; while same_proc "$p" "$s" && [ "$i" -lt 100 ]; do sleep 0.1; i=$((i+1)); done
    ! same_proc "$p" "$s" || exit 1
  fi
}
clear_state() {
  service_absent && stopped || exit 1
  rm -rf "$state"
  rm -f "$mock"/rule-live "$mock"/delay-insert "$mock"/insert-entered "$mock"/hang-delete-once "$mock"/delete-entered "$mock"/block-before-receipt "$mock"/before-receipt-entered "$mock"/release-before-receipt
}
cleanup() {
  [ ! -e "$init" ] || "$init" stop >/dev/null 2>&1 || :
  watcher_exited=yes
  if [ -f "$state/watch.ready" ]; then
    if read -r cb cp cs < "$state/watch.ready" && same_proc "$cp" "$cs"; then watcher_exited=no; fi
  fi
  if service_absent && [ "$watcher_exited" = yes ] &&
     [ ! -f "$mock/rule-live" ] && [ ! -f "$state/quarantined" ]; then
    rm -rf "$stage" "$state"
  else
    echo "vm_fixture_quarantined=$stage" >&2
  fi
}
trap cleanup EXIT

# Stop-first uses the unchanged CLI: a later open must fail before network
# preflight and leave the mock rule absent.
reset_state
"$init" start
wait_for ready
"$actor" stop >/dev/null
if "$actor" open >/dev/null 2>&1; then echo stop_first_opened_rule >&2; exit 1; fi
wait_for stopped
stop_service
clear_state
echo rescue_vm_stop_before_open=passed

# Open-first lock ordering: a transaction already holding FD8 delays stop,
# then stop.request is written only after that owner releases the lock.
reset_state
"$init" start
wait_for ready
(
  exec 8> "$state/tx.lock"
  flock -n 8 || exit 1
  : > "$mock/open-lock-held"
  while [ ! -f "$mock/open-lock-release" ]; do sleep 0.1; done
  flock -u 8
) & lock_holder=$!
wait_for open_lock_held
: > "$mock/expect-contention"
"$actor" stop >/dev/null & stopper=$!
wait_for flock_contended
[ ! -f "$state/stop.request" ] && kill -0 "$stopper" 2>/dev/null || {
  echo stop_wrote_request_while_open_lock_held >&2; exit 1;
}
: > "$mock/open-lock-release"
wait "$stopper"
wait "$lock_holder"
[ -f "$state/stop.request" ] || { echo stop_did_not_wait_for_open_lock >&2; exit 1; }
wait_for stopped
stop_service
clear_state
rm -f "$mock/open-lock-held" "$mock/open-lock-release" "$mock/expect-contention" "$mock/flock-contention"
echo rescue_vm_open_lock_before_stop=passed

# Kill the exact watcher with an active mock rule; procd must respawn and
# remove it. Exact state is seeded because a disposable VM's eth0 may be in
# br-lan; root-specific open preflight must never be weakened for the VM.
reset_state
seed_owned_rule
printf '%s\n' "$(( $(uptime_s) + 8 ))" > "$state/deadline"
"$init" start
wait_for ready
read -r b old_pid old_start < "$state/watch.ready"
kill -KILL "$old_pid"
wait_for new_ready
"$actor" stop >/dev/null
wait_for stopped
stop_service
clear_state
echo rescue_vm_watcher_sigkill_respawn=passed

# Losing the caller/SSH transport cannot remove the independent procd cleanup
# owner. HUP the caller surrogate after the rule is active.
reset_state
seed_owned_rule
"$init" start
wait_for ready
(sleep 20) & ssh_caller=$!
kill -HUP "$ssh_caller" 2>/dev/null || :
wait "$ssh_caller" 2>/dev/null || :
wait_for stopped
stop_service
clear_state
echo rescue_vm_caller_hup_cleanup=passed

# Killed opener before child receipt cannot be mistaken for absent; releasing
# the delayed child must lead to exact removal before terminal stopped.
reset_state
"$init" start
wait_for ready
: > "$mock/block-before-receipt"
: > "$state/insert.intent"
(
  sh -c 'p=$$; s=$(awk "{print \$22}" "/proc/$p/stat") || exit 1; printf "%s %s\n" "$p" "$s" > "$1" || exit 1; shift; exec iptables -w 2 "$@"' _ "$state/insert.pid" \
    -I zone_wan_input 2 -i eth0 -s 192.168.24.245/32 -m mac --mac-source 00:03:7f:ba:db:af \
    -d 192.168.24.250/32 -p tcp --dport 22001 -m conntrack --ctstate NEW \
    -m comment --comment wmesh-root-eth0-rescue-51-20261205 -j ACCEPT &
  wait
) & opener=$!
wait_for before_receipt_entered
kill -KILL "$opener" 2>/dev/null || :
wait "$opener" 2>/dev/null || :
wait_for quarantined
[ ! -f "$state/stopped" ] || exit 1
: > "$mock/release-before-receipt"
wait_for stopped
sleep 1
[ ! -f "$mock/rule-live" ] || { echo late_insert_survived >&2; exit 1; }
stop_service
clear_state
echo rescue_vm_late_insert_drained=passed

# First delete ignores TERM and never returns; watcher must KILL that exact
# child, then retry deletion and verify the untagged baseline.
reset_state
seed_owned_rule
"$init" start
wait_for ready
: > "$mock/hang-delete-once"
"$actor" stop >/dev/null
wait_for delete_entered
wait_for stopped
stop_service
clear_state
echo rescue_vm_hung_delete_retried=passed

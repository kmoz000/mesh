#!/bin/sh
# Draft, temporary root .38 eth0 SSH allow from .51 eth5. Never boot-enable.
# No bridge, route, radio, UCI or broad firewall reload writes.
set -eu
set +x
umask 077
action=${1:-status}
stage=/tmp/wmesh-root-eth0-rescue-51
state=/tmp/run/wmesh-root-eth0-rescue-51
watch_init=$stage/wmesh-root-eth0-rescue-51-watch
service=wmesh-root-eth0-rescue-51-watch
tag=wmesh-root-eth0-rescue-51-20261205
boot=$(cat /proc/sys/kernel/random/boot_id)
firewall_sha=c53d9d8f9b64e49c9303984d39315e73fd87c448d29f843e90c284015ab84c63
chain_sha=aba97dfe56085b3c94cb3a2e269708a123810dd8089d860799b6da4558648eae
rule="-i eth0 -s 192.168.24.245/32 -m mac --mac-source 00:03:7f:ba:db:af -d 192.168.24.250/32 -p tcp --dport 22001 -m conntrack --ctstate NEW -m comment --comment $tag -j ACCEPT"
fail() { echo "rescue_error=$1" >&2; exit 1; }
num() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
uptime_s() { awk '{split($1,a,"."); print a[1]}' /proc/uptime; }
proc_start() { awk '{print $22}' "/proc/$1/stat" 2>/dev/null || :; }
alive() { num "$1" && num "$2" && [ "$(proc_start "$1")" = "$2" ] && kill -0 "$1" 2>/dev/null &&
  case "$(awk '{print $3}' "/proc/$1/stat" 2>/dev/null || :)" in Z|X|'') return 1;; *) return 0;; esac; }
same_open() {
  alive "$1" "$2" && [ -r "/proc/$1/cmdline" ] &&
  tr '\000' '\n' < "/proc/$1/cmdline" | grep -Fxq "$stage/trial.sh" &&
  tr '\000' '\n' < "/proc/$1/cmdline" | grep -Fxq open
}
owned() { [ -d "$state" ] && [ ! -L "$state" ] && [ "$(stat -c '%u:%a' "$state")" = 0:700 ] &&
  [ -f "$state/boot" ] && [ ! -L "$state/boot" ] && [ "$(cat "$state/boot")" = "$boot" ]; }
snapshot() { iptables -w 2 -S zone_wan_input; }
rule_state() {
  lines=$(snapshot) || return 2
  tagged=$(printf '%s\n' "$lines" | grep -F -- "$tag" || :)
  [ -n "$tagged" ] || { echo absent; return 0; }
  [ "$(printf '%s\n' "$tagged" | wc -l | tr -d ' ')" = 1 ] || return 3
  iptables -w 2 -C zone_wan_input $rule >/dev/null 2>&1 || return 3
  echo present
}
chain_baseline() {
  lines=$(snapshot) || return 1
  [ "$(printf '%s\n' "$lines" | sha256sum | awk '{print $1}')" = "$chain_sha" ] || return 1
  [ "$(rule_state)" = absent ]
}
chain_owned() {
  lines=$(snapshot) || return 1
  [ "$(rule_state)" = present ] || return 1
  tagged=$(printf '%s\n' "$lines" | grep -F -- "$tag") || return 1
  [ "$(printf '%s\n' "$lines" | sed -n '3p')" = "$tagged" ] || return 1
  without=$(printf '%s\n' "$lines" | grep -Fv -- "$tag") || return 1
  [ "$(printf '%s\n' "$without" | sha256sum | awk '{print $1}')" = "$chain_sha" ]
}
network_ok() {
  [ ! -e /sys/class/net/eth0/master ] &&
  ip -4 -o addr show dev eth0 | grep -Fq '192.168.24.250/24' &&
  ip -4 route get 192.168.24.245 from 192.168.24.250 | grep -Fq 'dev eth0' &&
  ip neigh show 192.168.24.245 dev eth0 | grep -Fiq 'lladdr 00:03:7f:ba:db:af' &&
  netstat -lnt | grep -Eq '0\.0\.0\.0:22001[[:space:]]' &&
  iptables -w 2 -S INPUT | grep -Fqx -- '-A INPUT -i eth0 -m comment --comment "!fw3" -j zone_wan_input'
}
service_json() { ubus -S call service list "{\"name\":\"$service\"}"; }
watch_ready() {
  j=$(service_json) || return 1
  run=$(jsonfilter -s "$j" -e "@[\"$service\"].instances.instance1.running") || return 1
  cmd0=$(jsonfilter -s "$j" -e "@[\"$service\"].instances.instance1.command[0]") || return 1
  cmd1=$(jsonfilter -s "$j" -e "@[\"$service\"].instances.instance1.command[1]") || return 1
  cmd=$(jsonfilter -s "$j" -e "@[\"$service\"].instances.instance1.command[2]") || return 1
  pid=$(jsonfilter -s "$j" -e "@[\"$service\"].instances.instance1.pid") || return 1
  read -r b p s < "$state/watch.ready" || return 1
  [ "$run" = true ] && [ "$cmd0" = /bin/sh ] && [ "$cmd1" = "$stage/trial.sh" ] &&
  [ "$cmd" = watch ] && [ "$b" = "$boot" ] && [ "$pid" = "$p" ] && alive "$p" "$s"
}
child_owned() { read -r child_pid child_start < "$1" || return 1; num "$child_pid" && num "$child_start"; }
drain() {
  [ -f "$state/$1.intent" ] || return 0
  child_owned "$state/$1.pid" || return 1
  if alive "$child_pid" "$child_start"; then
    kill -TERM "$child_pid" 2>/dev/null || :; sleep 1
    alive "$child_pid" "$child_start" && kill -KILL "$child_pid" 2>/dev/null || :
    sleep 1
  fi
  ! alive "$child_pid" "$child_start"
}
spawn() {
  kind=$1; shift
  : > "$state/$kind.intent"
  sh -c 'exec 8>&-; p=$$; s=$(awk "{print \$22}" "/proc/$p/stat") || exit 1; printf "%s %s\n" "$p" "$s" > "$1" || exit 1; shift; exec iptables -w 2 "$@"' _ "$state/$kind.pid" "$@" &
  child=$!
  i=0
  while alive "$child" "$(proc_start "$child")" && [ "$i" -lt 4 ]; do sleep 1; i=$((i+1)); done
  if alive "$child" "$(proc_start "$child")"; then drain "$kind" || :; return 1; fi
  wait "$child" || return 1
  child_owned "$state/$kind.pid" && [ "$child_pid" = "$child" ]
}
cleanup_locked() {
  owned || return 1
  drain insert || return 1
  drain delete || return 1
  current=$(rule_state) || return 1
  if [ "$current" = present ]; then
    rm -f "$state/delete.intent" "$state/delete.pid"
    spawn delete -D zone_wan_input $rule || return 1
  fi
  chain_baseline || return 1
  : > "$state/stopped"
  rm -f "$state/active"
}
lock_wait() {
  lock_attempt=0
  while [ "$lock_attempt" -lt 3 ]; do
    flock -n 8 && return 0
    lock_attempt=$((lock_attempt+1))
    sleep 1
  done
  return 1
}
cleanup() (
  exec 8> "$state/tx.lock" || return 1
  lock_wait || return 1
  cleanup_locked
)
recover_open() {
  [ -f "$state/open.owner" ] && [ ! -L "$state/open.owner" ] || return 1
  read -r opid ostart < "$state/open.owner" || return 1
  same_open "$opid" "$ostart" || return 1
  kill -TERM "$opid" 2>/dev/null || :
  sleep 1
  same_open "$opid" "$ostart" && kill -KILL "$opid" 2>/dev/null || :
  sleep 1
  ! same_open "$opid" "$ostart"
}
preflight() {
  [ ! -e "$state" ] && [ ! -L "$state" ] || fail prior_state
  [ "$(sha256sum /etc/config/firewall | awk '{print $1}')" = "$firewall_sha" ] || fail firewall_config_changed
  [ "$(service_json)" = '{}' ] || fail watch_service_present
  network_ok && chain_baseline || fail root_network_or_chain_changed
}
case "$action" in
preflight) preflight; echo rescue=preflight_ok;;
arm)
  [ "$0" = "$stage/trial.sh" ] && [ "$(stat -c '%u:%a' "$stage")" = 0:700 ] && [ ! -L "$stage" ] || fail untrusted_stage
  [ -f "$0" ] && [ ! -L "$0" ] && [ "$(stat -c '%u:%a' "$0")" = 0:755 ] || fail untrusted_script
  [ -f "$watch_init" ] && [ ! -L "$watch_init" ] && [ "$(stat -c '%u:%a' "$watch_init")" = 0:755 ] || fail untrusted_watch_init
  preflight
  mkdir -m 0700 "$state" || fail state_create
  printf '%s\n' "$boot" > "$state/boot"
  printf '%s\n' "$(( $(uptime_s) + 45 ))" > "$state/arm.deadline"
  "$watch_init" start || fail watch_start
  i=0; until watch_ready; do i=$((i+1)); [ "$i" -lt 5 ] || fail watch_not_ready; sleep 1; done
  echo rescue=armed;;
open)
  exec 8> "$state/tx.lock" || fail lock_open_failed
  lock_wait || fail concurrent_transaction
  owned && watch_ready && [ ! -e "$state/insert.intent" ] && [ "$(uptime_s)" -lt "$(cat "$state/arm.deadline")" ] || fail not_armed
  [ ! -f "$state/stopped" ] && [ ! -f "$state/stop.request" ] || fail already_stopped
  printf '%s %s\n' "$$" "$(proc_start $$)" > "$state/open.owner"
  [ "$(rule_state)" = absent ] && chain_baseline && network_ok || fail chain_changed
  printf '%s\n' "$(( $(uptime_s) + 25 ))" > "$state/deadline"
  spawn insert -I zone_wan_input 2 $rule || fail insert_unresolved
  chain_owned && watch_ready || fail insert_unverified
  : > "$state/active"
  flock -u 8
  exec 8>&-
  echo rescue=open
  ;;
watch)
  owned || fail owner_changed
  printf '%s %s %s\n' "$boot" "$$" "$(proc_start $$)" > "$state/watch.ready"
  while [ ! -f "$state/insert.intent" ]; do
    [ "$(uptime_s)" -lt "$(cat "$state/arm.deadline")" ] || break
    [ -f "$state/stop.request" ] && break
    sleep 1
  done
  if [ -f "$state/insert.intent" ]; then
    while [ "$(uptime_s)" -lt "$(cat "$state/deadline" 2>/dev/null || echo 0)" ] && [ ! -f "$state/stop.request" ]; do sleep 1; done
  fi
  until cleanup; do : > "$state/quarantined"; recover_open || :; sleep 1; done
  rm -f "$state/quarantined"
  while :; do sleep 5; done;;
stop)
  owned || fail owner_changed
  exec 8> "$state/tx.lock" || fail lock_open_failed
  lock_wait || fail concurrent_transaction
  : > "$state/stop.request"
  flock -u 8; exec 8>&-
  echo rescue=stop_requested;;
verify) owned && [ -f "$state/stopped" ] && [ ! -e "$state/active" ] && chain_baseline || fail not_stopped; echo rescue=verified_stopped;;
disarm)
  owned && [ -f "$state/stopped" ] && chain_baseline || fail not_stopped
  read -r watch_boot watch_pid watch_start < "$state/watch.ready" || fail watch_identity_unreadable
  [ "$watch_boot" = "$boot" ] && num "$watch_pid" && num "$watch_start" || fail watch_identity_invalid
  "$watch_init" stop || fail watch_stop_failed
  i=0
  while [ "$i" -lt 6 ]; do
    if [ "$(service_json)" = '{}' ] && ! alive "$watch_pid" "$watch_start"; then break; fi
    i=$((i+1)); sleep 1
  done
  [ "$i" -lt 6 ] || fail watch_not_settled
  chain_baseline || fail rule_or_chain_changed
  echo rescue=disarmed;;
status) owned || fail owner_changed; echo "rule=$(rule_state || echo unknown)"; echo "watch=$(watch_ready && echo yes || echo no)"; echo "stopped=$([ -f "$state/stopped" ] && echo yes || echo no)";;
*) fail usage_preflight_arm_open_watch_stop_verify_disarm_status;;
esac

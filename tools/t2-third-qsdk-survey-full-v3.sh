#!/bin/sh
# Ephemeral .51 6/5 GHz full-survey receiver v3; no network configuration writes.
set -eu
set +x
umask 077
action=${1:-status}
band=${2:-}
case "$band" in
  6g) local_ip=10.98.99.2; root_ip=10.98.99.1; ifname=wmbhsta0 ;;
  5g) local_ip=10.99.99.2; root_ip=10.99.99.1; ifname=wmbhsta1 ;;
  *) echo survey_server_error=invalid_band >&2; exit 2 ;;
esac
stage=/tmp/wmesh-qsdk-survey-full-v3
state=/tmp/run/wmesh-qsdk-survey-full-v3-$band
other_state=/tmp/run/wmesh-qsdk-survey-full-v3-$([ "$band" = 6g ] && echo 5g || echo 6g)
other_service=wmesh-qsdk-survey-full-watch-v3-$([ "$band" = 6g ] && echo 5g || echo 6g)
init=$stage/wmesh-qsdk-survey-full-watch-v3-$band
service=wmesh-qsdk-survey-full-watch-v3-$band
boot=$(cat /proc/sys/kernel/random/boot_id)
fail() { echo "survey_server_error=$1" >&2; exit 1; }
number() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
uptime_s() { awk '{split($1,a,".");print a[1]}' /proc/uptime; }
decision_lock() {
  exec 8> "$state/decision.lock" || return 1
  n=0
  while ! flock -n 8; do
    [ "$n" -lt 2 ] || { exec 8>&-; return 1; }
    sleep 1; n=$((n+1))
  done
}
decision_unlock() { flock -u 8 && exec 8>&-; }
admission_lock() {
  [ ! -L "$stage/admission.lock" ] || return 1
  exec 9> "$stage/admission.lock" || return 1
  n=0
  while ! flock -n 9; do
    [ "$n" -lt 2 ] || { exec 9>&-; return 1; }
    sleep 1; n=$((n+1))
  done
  [ "$(stat -c '%u:%a' "$stage/admission.lock")" = 0:600 ] || {
    flock -u 9 || :; exec 9>&-; return 1;
  }
}
admission_unlock() { flock -u 9 && exec 9>&-; }
proc_start() { [ -r "/proc/$1/stat" ] && sed 's/^.*) //' "/proc/$1/stat" | awk '{print $20}'; }
same_proc() {
  number "$1" && number "$2" && [ "$(proc_start "$1")" = "$2" ] &&
  [ -r "/proc/$1/stat" ] &&
  case "$(sed 's/^.*) //' "/proc/$1/stat" | cut -c1)" in Z|X|'') false;; *) true;; esac
}
receipt_exited_file() {
  [ -f "$1" ] && [ ! -L "$1" ] || return 1
  read -r prior_pid prior_start prior_extra < "$1" || return 1
  number "$prior_pid" && number "$prior_start" && [ -z "${prior_extra:-}" ] || return 1
  [ ! -e "/proc/$prior_pid" ] && return 0
  [ -r "/proc/$prior_pid/stat" ] || return 1
  observed_start=$(proc_start "$prior_pid") || return 1
  number "$observed_start" || return 1
  [ "$observed_start" != "$prior_start" ] && return 0
  case "$(sed 's/^.*) //' "/proc/$prior_pid/stat" | cut -c1)" in Z|X) return 0;; esac
  return 1
}
legacy_idle() {
  legacy_stage=/tmp/wmesh-qsdk-survey-server
  if [ -e "$legacy_stage" ] || [ -L "$legacy_stage" ]; then
    [ -d "$legacy_stage" ] && [ ! -L "$legacy_stage" ] &&
    [ "$(stat -c '%u:%a' "$legacy_stage")" = 0:700 ] || return 1
    for legacy_file in server.sh wmesh-qsdk-survey-watch-6g wmesh-qsdk-survey-watch-5g; do
      [ ! -e "$legacy_stage/$legacy_file" ] && [ ! -L "$legacy_stage/$legacy_file" ] || return 1
    done
  fi
  for legacy_band in 6g 5g; do
    legacy_state=/tmp/run/wmesh-qsdk-survey-server-$legacy_band
    legacy_service=wmesh-qsdk-survey-watch-$legacy_band
    [ "$(ubus -S call service list "{\"name\":\"$legacy_service\"}")" = '{}' ] || return 1
    if [ -e "$legacy_state" ] || [ -L "$legacy_state" ]; then
      [ -d "$legacy_state" ] && [ ! -L "$legacy_state" ] &&
      [ "$(stat -c '%u:%a' "$legacy_state")" = 0:700 ] &&
      [ -f "$legacy_state/active" ] && [ ! -L "$legacy_state/active" ] &&
      [ "$(cat "$legacy_state/active")" = "$boot" ] &&
      [ -f "$legacy_state/disarmed" ] && [ ! -L "$legacy_state/disarmed" ] &&
      [ -f "$legacy_state/stopped" ] && [ ! -L "$legacy_state/stopped" ] &&
      [ ! -e "$legacy_state/quarantined" ] &&
      receipt_exited_file "$legacy_state/server.pid" &&
      legacy_watch_receipt="$legacy_state/watch.ready" &&
      [ -f "$legacy_watch_receipt" ] && [ ! -L "$legacy_watch_receipt" ] || return 1
      read -r legacy_boot legacy_pid legacy_start legacy_extra < "$legacy_watch_receipt" || return 1
      [ "$legacy_boot" = "$boot" ] && number "$legacy_pid" &&
      number "$legacy_start" && [ -z "${legacy_extra:-}" ] || return 1
      [ ! -e "/proc/$legacy_pid" ] && continue
      [ -r "/proc/$legacy_pid/stat" ] || return 1
      observed_start=$(proc_start "$legacy_pid") || return 1
      number "$observed_start" || return 1
      [ "$observed_start" != "$legacy_start" ] && continue
      case "$(sed 's/^.*) //' "/proc/$legacy_pid/stat" | cut -c1)" in Z|X) :;; *) return 1;; esac
    fi
  done
}
prior_v2_idle() {
  legacy_stage=/tmp/wmesh-qsdk-survey-full-v2
  if [ -e "$legacy_stage" ] || [ -L "$legacy_stage" ]; then
    [ -d "$legacy_stage" ] && [ ! -L "$legacy_stage" ] &&
    [ "$(stat -c '%u:%a' "$legacy_stage")" = 0:700 ] || return 1
    for legacy_file in server.sh wmesh-qsdk-survey-full-watch-v2-6g wmesh-qsdk-survey-full-watch-v2-5g; do
      [ ! -e "$legacy_stage/$legacy_file" ] && [ ! -L "$legacy_stage/$legacy_file" ] || return 1
    done
  fi
  for legacy_band in 6g 5g; do
    legacy_state=/tmp/run/wmesh-qsdk-survey-full-v2-$legacy_band
    legacy_service=wmesh-qsdk-survey-full-watch-v2-$legacy_band
    [ "$(ubus -S call service list "{\"name\":\"$legacy_service\"}")" = '{}' ] || return 1
    if [ -e "$legacy_state" ] || [ -L "$legacy_state" ]; then
      [ -d "$legacy_state" ] && [ ! -L "$legacy_state" ] &&
      [ "$(stat -c '%u:%a' "$legacy_state")" = 0:700 ] &&
      [ -f "$legacy_state/active" ] && [ ! -L "$legacy_state/active" ] &&
      [ "$(cat "$legacy_state/active")" = "$boot" ] &&
      [ -f "$legacy_state/disarmed" ] && [ ! -L "$legacy_state/disarmed" ] &&
      [ -f "$legacy_state/stopped" ] && [ ! -L "$legacy_state/stopped" ] &&
      [ ! -e "$legacy_state/quarantined" ] &&
      receipt_exited_file "$legacy_state/server.pid" &&
      legacy_watch_receipt="$legacy_state/watch.ready" &&
      [ -f "$legacy_watch_receipt" ] && [ ! -L "$legacy_watch_receipt" ] || return 1
      read -r legacy_boot legacy_pid legacy_start legacy_extra < "$legacy_watch_receipt" || return 1
      [ "$legacy_boot" = "$boot" ] && number "$legacy_pid" &&
      number "$legacy_start" && [ -z "${legacy_extra:-}" ] || return 1
      [ ! -e "/proc/$legacy_pid" ] && continue
      [ -r "/proc/$legacy_pid/stat" ] || return 1
      observed_start=$(proc_start "$legacy_pid") || return 1
      number "$observed_start" || return 1
      [ "$observed_start" != "$legacy_start" ] && continue
      case "$(sed 's/^.*) //' "/proc/$legacy_pid/stat" | cut -c1)" in Z|X) :;; *) return 1;; esac
    fi
  done
}
owned_stage() {
  [ "$0" = "$stage/server.sh" ] && [ -f "$0" ] && [ ! -L "$0" ] &&
  [ "$(stat -c '%u:%a' "$stage")" = 0:700 ] &&
  [ "$(stat -c '%u:%a' "$0")" = 0:755 ] &&
  [ -f "$stage/sha256" ] && [ ! -L "$stage/sha256" ] &&
  [ "$(stat -c '%u:%a' "$stage/sha256")" = 0:600 ] &&
  [ "$(cat "$stage/sha256")" = "$(sha256sum "$0" | awk '{print $1}')" ]
}
owned_state() {
  [ -d "$state" ] && [ ! -L "$state" ] &&
  [ "$(stat -c '%u:%a' "$state")" = 0:700 ]
}
route_guard_basic() {
  [ ! -e "/sys/class/net/$ifname/master" ] && [ ! -e /sys/class/net/eth5/master ] || return 1
  ip -o -4 addr show dev "$ifname" | grep -Fq "inet $local_ip/30 " || return 1
  ip -4 route get "$root_ip" from "$local_ip" | grep -Fq "from $local_ip dev $ifname" || return 1
  defaults=$(ip -4 route show default) || return 1
  printf '%s\n' "$defaults" | grep -Eq '^default via 10\.98\.99\.1 dev wmbhsta0 metric 100 *$' || return 1
  printf '%s\n' "$defaults" | grep -Eq '^default via 10\.99\.99\.1 dev wmbhsta1 metric 300 *$' || return 1
  printf '%s\n' "$defaults" | grep -Eq '^default via 192\.168\.24\.1 dev eth5 proto static src 192\.168\.24\.245 metric 500 *$' || return 1
  ip -4 route get 1.1.1.1 | grep -Fq 'dev wmbhsta0'
}
route_guard() {
  route_guard_basic || return 1
  [ "$band" != 5g ] || sh /usr/libexec/wmesh-third-5g-uplink-guard verify >/dev/null 2>&1
}
input_guard() {
  input=$(iptables -w 2 -S INPUT) || return 1
  [ "$(printf '%s\n' "$input" | head -n 1)" = '-P INPUT ACCEPT' ] &&
  ! printf '%s\n' "$input" | grep -Eq -- '-i wmbhsta[01]|--in-interface wmbhsta[01]'
}
listener() {
  case "$band" in 6g) local_hex=0263620A:1451;; 5g) local_hex=0263630A:1451;; esac
  awk -v local="$local_hex" '$2==local && $4=="0A" {found=1} END {exit !found}' /proc/net/tcp
}
port_free() {
  awk '$2 ~ /:1451$/ && $4 == "0A" {found=1} END {exit found}' /proc/net/tcp /proc/net/tcp6
}
watch_snapshot() { ubus -S call service list "{\"name\":\"$service\"}"; }
watch_owned() {
  snapshot=$(watch_snapshot) || return 1
  run=$(jsonfilter -s "$snapshot" -e "@[\"$service\"].instances.instance1.running") || return 1
  wpid=$(jsonfilter -s "$snapshot" -e "@[\"$service\"].instances.instance1.pid") || return 1
  cmd0=$(jsonfilter -s "$snapshot" -e "@[\"$service\"].instances.instance1.command[0]") || return 1
  cmd1=$(jsonfilter -s "$snapshot" -e "@[\"$service\"].instances.instance1.command[1]") || return 1
  cmd2=$(jsonfilter -s "$snapshot" -e "@[\"$service\"].instances.instance1.command[2]") || return 1
  cmd3=$(jsonfilter -s "$snapshot" -e "@[\"$service\"].instances.instance1.command[3]") || return 1
  [ "$run" = true ] && [ "$cmd0" = /bin/sh ] && [ "$cmd1" = "$stage/server.sh" ] &&
  [ "$cmd2" = watch ] && [ "$cmd3" = "$band" ] && number "$wpid" || return 1
  read -r ready_boot ready_pid ready_start < "$state/watch.ready" || return 1
  [ "$ready_boot" = "$boot" ] && [ "$ready_pid" = "$wpid" ] && same_proc "$wpid" "$ready_start"
}
child_receipt() {
  [ -f "$state/server.pid" ] && [ ! -L "$state/server.pid" ] || return 1
  read -r child_pid child_start < "$state/server.pid" || return 1
  number "$child_pid" && number "$child_start"
}
drain_child() {
  [ -f "$state/launch.intent" ] || return 0
  child_receipt || return 1
  if same_proc "$child_pid" "$child_start"; then
    case "$(cat "/proc/$child_pid/comm" 2>/dev/null || :)" in iperf3|sh) :;; *) return 1;; esac
    kill -TERM "$child_pid" 2>/dev/null || :
    sleep 1
    if same_proc "$child_pid" "$child_start"; then kill -KILL "$child_pid" 2>/dev/null || :; fi
    sleep 1
  fi
  ! same_proc "$child_pid" "$child_start"
}
watch_loop() {
  owned_stage || fail stage_changed
  owned_state || fail state_untrusted
  [ -f "$state/active" ] && [ "$(cat "$state/active")" = "$boot" ] || fail state_or_boot_changed
  printf '%s %s %s\n' "$boot" "$$" "$(proc_start $$)" > "$state/watch.ready"
  deadline=$(cat "$state/deadline") || fail deadline_unreadable
  number "$deadline" || fail deadline_invalid
  last_legacy_check=0
  while :; do
    if [ -f "$state/stopped" ]; then sleep 5; continue; fi
    # Runtime polling must not contend for xtables with the standby owner.
    # Full firewall and owner verification is only done before launch.
    route_guard_basic || : > "$state/stop.request"
    now=$(uptime_s)
    if [ "$((now - last_legacy_check))" -ge 5 ]; then
      legacy_idle && prior_v2_idle || : > "$state/stop.request"
      last_legacy_check=$now
    fi
    if [ ! -f "$state/launch.intent" ]; then
      if [ -f "$state/stop.request" ] || [ "$(uptime_s)" -ge "$deadline" ]; then
        decision_lock || { : > "$state/quarantined"; sleep 1; continue; }
        if [ -f "$state/launch.intent" ]; then decision_unlock || fail decision_unlock_failed; continue; fi
        if listener; then
          : > "$state/quarantined"
          decision_unlock || fail decision_unlock_failed
          sleep 1; continue
        fi
        : > "$state/stopped"
        decision_unlock || fail decision_unlock_failed
      fi
      sleep 1; continue
    fi
    if ! child_receipt; then
      if [ -f "$state/stop.request" ] || [ "$(uptime_s)" -ge "$deadline" ] ||
         [ "$(uptime_s)" -ge "$(cat "$state/launch.deadline")" ]; then : > "$state/quarantined"; fi
      sleep 1; continue
    fi
    if [ -f "$state/stop.request" ] || [ "$(uptime_s)" -ge "$deadline" ] ||
       ! same_proc "$child_pid" "$child_start"; then
      if drain_child && ! listener; then
        rm -f "$state/quarantined"
        : > "$state/stopped"
      else
        : > "$state/quarantined"
      fi
    fi
    sleep 1
  done
}
case "$action" in
  preflight)
    [ "$(id -u)" = 0 ] && owned_stage || fail untrusted_stage
    command -v flock >/dev/null 2>&1 || fail flock_unavailable
    [ ! -e "$state" ] && [ ! -L "$state" ] || fail prior_trial_state
    if [ -e "$other_state" ]; then
      [ -d "$other_state" ] && [ ! -L "$other_state" ] &&
      [ "$(stat -c '%u:%a' "$other_state")" = 0:700 ] &&
      [ -f "$other_state/disarmed" ] || fail other_trial_not_disarmed
    fi
    [ "$(ubus -S call service list "{\"name\":\"$other_service\"}")" = '{}' ] || fail other_service_active
    [ -f "$init" ] && [ ! -L "$init" ] && [ "$(stat -c '%u:%a' "$init")" = 0:755 ] || fail init_untrusted
    [ "$(watch_snapshot)" = '{}' ] || fail service_collision
    route_guard && input_guard && legacy_idle && prior_v2_idle && port_free || fail route_input_or_port_changed
    echo "survey_server=preflight_ok band=$band"
    ;;
  start)
    admission_lock || fail admission_lock_failed
    sh "$0" preflight "$band" || { admission_unlock || :; fail preflight_failed; }
    mkdir -m 700 "$state" || fail state_create_failed
    owned_state || fail state_untrusted
    printf '%s\n' "$boot" > "$state/active"
    printf '%s\n' "$(( $(uptime_s) + 35 ))" > "$state/deadline"
    admission_unlock || fail admission_unlock_failed
    "$init" start || fail service_start_failed
    i=0
    while ! watch_owned && [ "$i" -lt 6 ]; do sleep 1; i=$((i+1)); done
    watch_owned || fail watcher_not_ready
    route_guard && input_guard && legacy_idle && prior_v2_idle && port_free || fail route_input_or_port_changed
    decision_lock || fail decision_lock_failed
    [ ! -f "$state/stop.request" ] && [ ! -f "$state/stopped" ] &&
      [ ! -f "$state/quarantined" ] && [ "$(uptime_s)" -lt "$(cat "$state/deadline")" ] ||
      { decision_unlock || :; fail stopped_or_expired_before_launch; }
    printf '%s\n' "$(( $(uptime_s) + 7 ))" > "$state/launch.deadline"
    : > "$state/launch.intent"
    decision_unlock || fail decision_unlock_failed
    nohup sh -c 'p=$$; s=$(sed "s/^.*) //" "/proc/$p/stat" | awk "{print \$20}") || exit 1; printf "%s %s\n" "$p" "$s" > "$1" || exit 1; exec iperf3 -s -1 -J -B "$2" --bind-dev "$3" -p 5201' _ "$state/server.pid" "$local_ip" "$ifname" \
      > "$state/server.log" 2>&1 </dev/null &
    i=0
    while [ "$i" -lt 6 ]; do child_receipt && listener && break; sleep 1; i=$((i+1)); done
    child_receipt && listener && watch_owned || fail server_or_watcher_not_ready
    : > "$state/launch.complete"
    echo "survey_server=ready band=$band deadline=$(cat "$state/deadline")"
    ;;
  watch) watch_loop ;;
  stop)
    owned_state || fail state_untrusted
    [ -f "$state/active" ] && [ "$(cat "$state/active")" = "$boot" ] || fail state_or_boot_changed
    decision_lock || fail decision_lock_failed
    : > "$state/stop.request"
    decision_unlock || fail decision_unlock_failed
    echo survey_server=stop_requested
    ;;
  verify)
    owned_state || fail state_untrusted
    [ -f "$state/stopped" ] && [ ! -f "$state/quarantined" ] && watch_owned && ! listener || fail unresolved
    if child_receipt; then ! same_proc "$child_pid" "$child_start" || fail child_still_alive; fi
    echo survey_server=verified_stopped
    ;;
  disarm)
    owned_state || fail state_untrusted
    sh "$0" verify "$band" >/dev/null || fail unsafe_to_disarm
    read -r ready_boot ready_pid ready_start < "$state/watch.ready" || fail watcher_receipt_unreadable
    "$init" stop || fail service_stop_failed
    i=0
    while [ "$i" -lt 15 ]; do
      [ "$(watch_snapshot)" = '{}' ] && ! same_proc "$ready_pid" "$ready_start" && break
      sleep 1; i=$((i+1))
    done
    [ "$(watch_snapshot)" = '{}' ] && ! same_proc "$ready_pid" "$ready_start" || fail disarm_unresolved
    : > "$state/disarmed"
    echo survey_server=disarmed
    ;;
  status)
    owned_state || fail state_untrusted
    [ -f "$state/active" ] || fail no_state
    echo "boot=$boot band=$band active=yes"
    echo "watch_owned=$(watch_owned && echo yes || echo no)"
    echo "server_owned=$(child_receipt && same_proc "$child_pid" "$child_start" && echo yes || echo no)"
    echo "stopped=$([ -f "$state/stopped" ] && echo yes || echo no)"
    echo "quarantined=$([ -f "$state/quarantined" ] && echo yes || echo no)"
    echo "deadline=$(cat "$state/deadline" 2>/dev/null || :)"
    ;;
  *) fail usage_preflight_start_watch_stop_verify_disarm_status ;;
esac

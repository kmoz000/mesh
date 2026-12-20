#!/bin/sh
# QSDK disposable procd respawn rehearsal. All service executable and mount
# targets are under an existing private tmpfs stage, never installed paths.
set -eu
umask 077
token=${2:-}
case "$token" in ''|*[!a-f0-9]*) exit 2;; esac
[ "${#token}" = 16 ] || exit 2
d=/tmp/camesh-bind-$token
svc=camesh-bind-$token
[ "$(id -u)" = 0 ] && [ ! -L "$d" ] && [ -d "$d" ] &&
[ "$(stat -c %u:%a "$d")" = 0:700 ] || exit 2
case "$0" in "$d"/trial) ;; *) exit 2;; esac
awk '$2=="/tmp" && $3=="tmpfs"{ok=1}END{exit !ok}' /proc/mounts
cd "$d"
list(){ ubus -t 3 call service list "{\"name\":\"$svc\",\"verbose\":true}"; }
absent(){ value=$(list) && [ "$(echo "$value" | tr -d ' \t\r\n')" = '{}' ]; }
mounted(){ awk -v p="$d/sleep" '$5==p{ok=1}END{exit !ok}' /proc/self/mountinfo; }
hash(){ sha256sum "$1" | awk '{print $1}'; }
lock(){ exec 9>"$d/lock"; flock -x -w 5 9; }
unlock(){ flock -u 9; exec 9>&-; }
active(){ test -f "$d/armed" && test ! -f "$d/disarming"; }
cleanup(){
 lock || return 1
 touch "$d/disarming" || return 1
 if test -f "$d/owned"; then
  ubus -t 3 call service delete "{\"name\":\"$svc\"}" >/dev/null 2>&1 || :
  absent || return 1
 fi
 if mounted; then
  [ "$(stat -c %d:%i "$d/sleep")" = "$(stat -c %d:%i "$d/candidate")" ] && umount -l "$d/sleep" || return 1
 fi
 ! mounted || return 1
 test ! -f "$d/owned" || [ "$(hash "$d/sleep")" = "$(cat "$d/base.sha")" ] || return 1
 rm -f "$d/armed"
 unlock
 echo cleanup=service_absent_mount_absent
}
candidate_digest=${3:-}
snapshot(){
 list > "$d/read.json" || return 1
 inst="@['$svc'].instances.instance1"
 pid=$(jsonfilter -i "$d/read.json" -e "$inst.pid") || return 1
 case "$pid" in ''|1|*[!0-9]*) return 1;; esac
 [ "$(jsonfilter -i "$d/read.json" -e "$inst.running")" = true ] || return 1
 [ "$(jsonfilter -i "$d/read.json" -e "$inst.command[0]")" = "$d/sleep" ] || return 1
 [ "$(jsonfilter -i "$d/read.json" -e "$inst.command[1]")" = 300 ] || return 1
 [ "$(jsonfilter -i "$d/read.json" -e "$inst.env.CAMESH_TRIAL")" = "$token" ] || return 1
 for key in command env respawn; do jsonfilter -i "$d/read.json" -e "$inst.$key" || return 1; done > "$d/current-definition"
 ticks=$(awk '{print $22}' "/proc/$pid/stat") || return 1
 exe=$(readlink "/proc/$pid/exe") || return 1
 inode=$(stat -L -c %d:%i "/proc/$pid/exe") || return 1
 # QSDK renders the detached running executable path as "/" after MNT_DETACH.
 # Match its open device/inode directly to one of our private stage files.
 [ "$inode" = "$(cat "$d/base.inode")" ] || [ "$inode" = "$(stat -c %d:%i "$d/candidate")" ] || return 1
 exe_sha=$(hash "/proc/$pid/exe") || return 1
}
wait_hash(){
 n=0
 while active && [ "$n" -lt 7 ]; do
  if snapshot && [ "$exe_sha" = "$1" ]; then echo "phase=$2 pid=$pid ticks=$ticks exe_sha=$exe_sha"; return 0; fi
  n=$((n+1)); sleep 1
 done
 return 1
}
signal_exact(){
 lock
 active && snapshot && [ "$pid:$ticks:$exe_sha" = "$1" ] && cmp -s "$d/original-definition" "$d/current-definition" || exit 1
 kill -TERM "$pid"
 unlock
}
case "${1:-}" in
cleanup)
 cleanup;;
watch)
 while [ -f "$d/armed" ] && [ "$(awk '{print int($1)}' /proc/uptime)" -lt "$(cat "$d/deadline")" ]; do sleep 1; done
 while [ -f "$d/armed" ]; do sh "$d/trial" cleanup "$token" && break; sleep 1; done;;
run|expire)
 [ "$(readlink /proc/1/ns/mnt)" = "$(readlink /proc/$$/ns/mnt)" ] || exit 2
 absent && [ ! -e armed ] && [ ! -e owned ] && [ ! -e sleep ] && [ ! -L candidate ] && [ -f candidate ] && [ "$(hash candidate)" = "$candidate_digest" ] || exit 2
 cp /bin/busybox sleep; chmod 700 candidate sleep
 hash sleep > base.sha
 stat -c %d:%i sleep > base.inode
 [ "$(cat base.sha)" != "$candidate_digest" ] || exit 2
 ttl=40; [ "$1" != expire ] || ttl=15
 echo "$(( $(awk '{print int($1)}' /proc/uptime) + ttl ))" > deadline
 touch armed
 nohup sh "$d/trial" watch "$token" </dev/null >watch.log 2>&1 &
 watcher=$!; kill -0 "$watcher"
 trap 'exec 9>&-; sh "$d/trial" cleanup "$token"' EXIT
 lock; active && absent || exit 1
 touch owned
 ubus -t 3 call service set "{\"name\":\"$svc\",\"instances\":{\"instance1\":{\"command\":[\"$d/sleep\",\"300\"],\"env\":{\"CAMESH_TRIAL\":\"$token\"},\"respawn\":[\"3600\",\"1\",\"5\"]}}}"
 unlock
 base=$(cat base.sha)
 wait_hash "$base" initial; cp current-definition original-definition
 original="$pid:$ticks:$exe_sha"
 lock; active || exit 1; mount -o bind "$d/candidate" "$d/sleep"; mounted; unlock
 signal_exact "$original"; wait_hash "$candidate_digest" candidate
 cmp -s original-definition current-definition
 if [ "$1" = expire ]; then
  echo "candidate_left_to_local_timer=true"
  trap - EXIT
  exit 0
 fi
 replacement="$pid:$ticks:$exe_sha"
 lock; active && mounted && [ "$(stat -c %d:%i sleep)" = "$(stat -c %d:%i candidate)" ] || exit 1
 umount -l "$d/sleep"; ! mounted; [ "$(hash sleep)" = "$base" ]; unlock
 signal_exact "$replacement"; wait_hash "$base" restored
 cmp -s original-definition current-definition
 [ "$original" != "$pid:$ticks:$exe_sha" ] || exit 1
 echo "definition_sha=$(hash original-definition)"
 cleanup
 trap - EXIT;;
*) exit 2;;
esac

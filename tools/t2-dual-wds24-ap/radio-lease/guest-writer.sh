#!/bin/sh
# Run on a disposable OpenWrt guest with the target writer and a private
# vendor-tool simulator placed by the harness. No radio is required.
set -eu
umask 077
d=/tmp/ca-qsdkrpt-writer-test
[ ! -e "$d" ] && [ ! -e /usr/sbin/cfg80211tool.1 ] || exit 1
mkdir -m700 "$d"
cleanup(){ rm -f /usr/sbin/cfg80211tool.1; rm -rf "$d"; }
trap cleanup EXIT
cp "$2" /usr/sbin/cfg80211tool.1
chmod 700 /usr/sbin/cfg80211tool.1
for trial in enabled frozen-before-send writer-died; do
 mkdir -m700 "$d/$trial"
 (
 cd "$d/$trial"; : >writer.lock; echo 0 >journal; echo 0 >value
 case "$trial" in
 enabled) "$1" apply; [ "$(cat value)" = 1 ];;
 frozen-before-send|writer-died)
   touch freeze; "$1" apply & pid=$!
   for t in $(seq 50); do [ -f frozen ] && break; sleep .1; done
   [ -f frozen ] && [ "$(awk '{print $3}' /proc/"$pid"/stat)" = T ]
   if [ "$trial" = writer-died ]; then kill -KILL "$pid"; wait "$pid" 2>/dev/null || :; fi
   ;;
 esac
 touch closing
 "$1" cancel
 if [ "$trial" = frozen-before-send ]; then wait "$pid" 2>/dev/null || :; [ ! -e /proc/"$pid" ]; fi
 [ "$(cat value)" = 0 ] || "$1" reset
 touch restored
 [ "$(cat value)" = 0 ] && ! "$1" apply && ! "$1" reset
 echo "$trial: recovered=0 stale_apply_refused=1"
 )
done
# Replay the two actual local watchdog loops with modeled telemetry. The
# writer and fencing paths above and below use the shipping ARM executable.
mkdir -m700 "$d/watch"
q=$d/watch; mkdir "$q/owner"; cd "$q/owner"; s=$q; q=$PWD
printf '0\n' > journal; touch writer.lock; echo 0 >value
mkdir -m700 "$d/owner"; cp "$1" "$d/owner/policy-write"
policy_src=$3
sed -n '/^restore_policy()(/,/^start_policy(){/{ /^start_policy(){/!p; }' "$policy_src" >"$q/watch.inc"
(
 . "$q/watch.inc"
 d=$d/owner
 same_stock(){ return 0; }; admitted(){ return 0; }
 getval(){ [ "$(cat "$q/value")" = "$2" ]; }
 now(){ cut -d. -f1 /proc/uptime; }
 usleep(){ sleep .1; }
 echo "$(( $(now)+3 ))" >due
 watch_policy primary >primary.log 2>&1 & pid1=$!
 watch_policy backup >backup.log 2>&1 & pid2=$!
 for t in $(seq 30); do [ -f primary.armed ] && [ -f backup.armed ] && break; sleep .1; done
 [ -f primary.armed ] && [ -f backup.armed ]
 "$d/policy-write" apply; [ "$(cat value)" = 1 ]; touch active
 # The second independent local watchdog must restore if the first is gone.
 kill -KILL "$pid1"; wait "$pid1" 2>/dev/null || :
 wait "$pid2"
 [ -f restored ] && [ -f backup.done ] && [ "$(cat value)" = 0 ]
 echo 'primary killed after activation: independent deadline restored prior zero'
)

#!/bin/sh
# An explicit, short .39-only lease on the shared 5 GHz repeater flag.
set -eu
umask 077
d=/tmp/camesh-split-wds-ap
[ "$0" = "$d/independent" ] || exit 2
DUAL_WDS_TEST_SOURCE_ONLY=1
. "$d/guard"
q=$s/independent5
now(){ cut -d. -f1 /proc/uptime; }
stock(){
 printf '%s %s %s %s' "$(cat /proc/sys/kernel/random/boot_id)" "$(cat /sys/class/net/ath1/ifindex)" "$(cat /sys/class/net/ath1/address)" "$(cat /sys/class/net/ath1/phy80211/index)"
}
same_stock(){
 [ "$(stock)" = "$(cut -d' ' -f1-4 "$q/identity")" ] &&
 [ "$(cat /sys/class/net/ath1/cfg80211_xmlfile)" = qcacommands_vap.xml ]
}
getval(){
 out=$(/usr/sbin/cfg80211tool.1 -i "$1" -f /lib/wifi/qcacommands_vap.xml -h none --START_CMD --get_athnewind --RESPONSE --get_athnewind --END_CMD) || return 1
 [ "$out" = "$(printf '%s\tget_athnewind:%s' "$1" "$2")" ]
}
admitted(){
 leaf_mode && pair_live && same_stock || return 1
 read -r boot index mac phy tx ti <"$q/identity"
 [ "$(sed -n 's/^five_ifname=//p' "$d/ready")" = "$tx" ] &&
 [ "$(cat "/sys/class/net/$tx/phy80211/index")" = "$phy" ] &&
 [ "$(cat "/sys/class/net/$tx/ifindex")" = "$ti" ] &&
 ip -4 route get 192.168.24.250 from 192.168.24.252 | grep -q 'dev eth0 ' || return 1
 for f in /sys/class/net/*; do
   [ -r "$f/phy80211/index" ] || continue
   [ "$(cat "$f/phy80211/index")" = "$phy" ] || continue
   case "${f##*/}" in
     ath1|wifi1|"$tx") ;;
     "$tx".sta[0-9]*) [ "$(basename "$(readlink "$f/master")")" = "$br" ] || return 1;;
     cawds26) [ -f "$s/leaf/armed" ] || return 1;;
     *) return 1;;
   esac
 done
}
restore_policy()(
 cd "$q" || exit 1
 : > closing
 # Wait for normal leaf teardown before restoring the dependent-radio policy.
 if [ -d "$s/leaf" ] && [ ! -e "$s/leaf/restored" ]; then
   : > "$s/leaf/stop"
   for i in $(seq 50); do [ -f "$s/leaf/restored" ] && break; usleep 100000; done
 fi
 # A leaf lingering beyond its lease is handled by the AP owner and its
 # independent backups, with the same pidfd-bound leaf cleanup. Hold the
 # independent policy through deletion so a teardown cannot reset the APs.
 if [ -e /sys/class/net/cawds26 ]; then : >"$d/stop"; exit 1; fi
 [ -f journal ] && same_stock || exit 1
 [ ! -f restored ] || { getval ath1 0; exit $?; }
 "$d/policy-write" cancel || exit 1
 if ! getval ath1 0; then
   getval ath1 1 && "$d/policy-write" reset && getval ath1 0 || exit 1
 fi
 [ ! -e /sys/class/net/cawds26 ] || exit 1
 : > restored
)
watch_policy(){
 : >"$q/$1.armed"
 while [ ! -f "$q/closing" ] && [ ! -f "$q/stop" ] && [ ! -f "$s/closing" ] && [ ! -f "$d/stop" ] && [ "$(now)" -lt "$(cat "$q/due")" ]; do
   [ ! -f "$s/leaf/stop" ] || break
   if [ "$1" = primary ] && [ -f "$q/active" ]; then
     admitted && getval ath1 1 || break
   fi
   usleep 250000
 done
 for i in 1 2 3; do restore_policy && { : >"$q/$1.done"; return 0; }; sleep 1; done
 return 1
}
start_policy(){
 [ "$(id -u)" = 0 ] && private "$d" 700 && private "$d/independent" 700 && private "$d/policy-write" 700 &&
 private "$d/independent5-opt-in" 600 && [ "$(cat "$d/independent5-opt-in")" = 1 ] &&
 [ ! -e "$q" ] && [ ! -e /sys/class/net/cawds26 ] && leaf_mode && pair_live || return 1
 # Require the kernel and userspace pair for which the control was traced.
 (cd / && sha256sum -c - <<'SUMS'
f29811c727b310f0cd77c4f00fa2ceedf5da5295ee6c8ad60e0dfe850cdf609e  lib/modules/5.4.213/umac.ko
845e645b5780c41b8e73ffbcd5fc52fa21ff8e8e5344a28fcc4a094fd95c259a  usr/sbin/cfg80211tool.1
43546c1cf28caa3db7d5a5ba8d1db95b41f2ae9c9a834aa995cbe74f90460a98  lib/wifi/qcacommands_vap.xml
SUMS
 ) || return 1
 tx=$(sed -n 's/^five_ifname=//p' "$d/ready")
 case "$tx" in ath[4-9]|ath[12][0-9]|ath3[01]) :;; *) return 1;; esac
 due=$(( $(now) + 48 )); [ "$due" -lt "$(cat "$s/deadline")" ] || return 1
 mkdir -m700 "$q" || return 1
 printf '%s %s %s\n' "$(stock)" "$tx" "$(cat "/sys/class/net/$tx/ifindex")" >"$q/identity"
 admitted && getval ath1 0 && getval "$tx" 0 || return 1
 echo "$due" >"$q/due"; : >"$q/writer.lock"; echo 0 >"$q/journal"
 for role in primary backup; do
   (trap '' HUP; exec /bin/sh "$0" "$role") </dev/null >"$q/$role.log" 2>&1 &
   for i in $(seq 20); do [ -f "$q/$role.armed" ] && break; usleep 50000; done
   [ -f "$q/$role.armed" ] || return 1
 done
 (cd "$q" && admitted && "$d/policy-write" apply && getval ath1 1 && getval "$tx" 1 && ln identity active) || { : >"$q/stop"; return 1; }
 printf 'athnewind=1 stock=ath1 private=%s prior=0 deadline_uptime=%s\n' "$tx" "$due"
}
case "${1:-}" in
 start) start_policy;;
 primary|backup) watch_policy "$1";;
 stop) [ ! -d "$q" ] || : >"$q/stop";;
 recover) [ -f "$s/closing" ] && restore_policy;;
 *) exit 2;;
esac

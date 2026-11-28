#!/bin/sh
# Run only on the T2 root over independent wired management. This temporary
# EHT320 trial always restores the previously active EHT160 radio profile.
# Stage /tmp/wmeshd-candidate320 and /tmp/wmeshd-root-ap-320 first.
set -eu

candidate=${WMESH_TRIAL_BINARY:-/tmp/wmeshd-candidate320}
supervisor=${WMESH_TRIAL_SUPERVISOR:-/tmp/wmeshd-root-ap-320}
duration=${WMESH_TRIAL_SECONDS:-90}
case "$duration" in ''|*[!0-9]*) echo 'invalid duration' >&2; exit 2;; esac
[ "$duration" -ge 30 ] && [ "$duration" -le 180 ] || { echo 'duration must be 30..180 seconds' >&2; exit 2; }
[ "$(uci -q get wmesh.global.role)" = root ] || { echo 'not the root T2' >&2; exit 2; }
[ "$(uci -q get wireless.wifi2.htmode)" = EHT160 ] || { echo 'root wifi2 is not at EHT160 baseline' >&2; exit 2; }
[ "$(uci -q get wireless.wifi2.channel)" = 129 ] || { echo 'root wifi2 is not on channel 129' >&2; exit 2; }
case "$(cat /tmp/sysinfo/board_name 2>/dev/null || :)" in ap-sdxpinn*) echo 'QSDK may commit wireless changes on this board' >&2; exit 2;; esac
ip route show default | grep -q 'dev eth0' || { echo 'no independent eth0 default route' >&2; exit 2; }
[ -x "$candidate" ] && [ -x "$supervisor" ] || { echo 'candidate or supervisor missing' >&2; exit 2; }
[ ! -n "$(uci -q changes wireless)" ] || { echo 'pre-existing pending wireless changes' >&2; exit 2; }
sh -n "$supervisor" || exit 2
"$candidate" selftest >/dev/null || exit 2
baseline=$(sha256sum /etc/config/wireless | awk '{print $1}')
run_dir=$(mktemp -d /tmp/wmesh-eht320-trial.XXXXXX)
chmod 0700 "$run_dir"
cp -p /etc/config/wireless "$run_dir/wireless.before"
trial_pid=
restored=0

restore() {
 [ "$restored" = 0 ] || return 0
 restored=1
 echo 'restoring EHT160 baseline'
 [ -n "$trial_pid" ] && { kill "$trial_pid" 2>/dev/null || :; wait "$trial_pid" 2>/dev/null || :; }
 cp -p "$run_dir/wireless.before" /etc/config/wireless || :
 uci -q revert wireless.wifi2.htmode || :
 wifi reload_legacy wifi2 || :
 /etc/init.d/wmeshd-root-ap restart || :
 if [ "$(sha256sum /etc/config/wireless | awk '{print $1}')" != "$baseline" ]; then
   echo 'WARNING: /etc/config/wireless changed; inspect and restore its snapshot' >&2
 fi
 echo 'rollback complete'
}
trap restore EXIT HUP INT TERM

echo "baseline wireless_sha=$baseline duration=${duration}s"
/etc/init.d/wmeshd-root-ap stop
uci set wireless.wifi2.htmode=EHT320
wifi reload_legacy wifi2
WMESH_ROOT_AP_BIN="$candidate" WMESH_ROOT_AP_WIDTH_MHZ=320 \
 WMESH_ROOT_AP_CENTER=159 WMESH_ROOT_AP_CHANNEL=129 WMESH_ROOT_AP_RADIO=wifi2 \
 WMESH_ROOT_AP_IF=wmbh0 WMESH_ROOT_AP_BAND=6g \
 "$supervisor" >"$run_dir/supervisor.log" 2>&1 &
trial_pid=$!

i=0
while [ "$i" -lt 30 ]; do
 if iw dev wmbh0 info 2>/dev/null | grep -q 'width: 320 MHz' &&
    iw dev wmbh0 station get 00:03:7f:12:1b:1b 2>/dev/null | grep -q 'associated:[[:space:]]*yes'; then
   echo "EHT320 root AP active; supervisor_pid=$trial_pid; log=$run_dir/supervisor.log"
   break
 fi
 sleep 1
 i=$((i + 1))
done
[ "$i" -lt 30 ] || { echo 'EHT320 root AP association failed' >&2; exit 1; }
sleep "$duration"

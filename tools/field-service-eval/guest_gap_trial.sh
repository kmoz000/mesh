#!/bin/sh
# Disposable OpenWrt hwsim guest only; requires /root/client-roam.sh up SAE.
set -eu
D=/tmp/vlab-client-roam
O=/tmp/field-gap-trial
mkdir -p "$O"
STA=$(ip netns exec wr-client cat /sys/class/net/sta0/address)
ROOT_BSSID=$(ip netns exec wr-root cat /sys/class/net/ap0/address)
BOOT=$(cat /proc/sys/kernel/random/boot_id)
ip netns exec wr-client iw dev sta0 link | grep -q '^Connected'
ip netns exec wr-root hostapd_cli -p "$D/wr-root.ctrl" -i ap0 sta "$STA" | grep -q '\[AUTHORIZED\]'
wpa_cli -p "$D/sta.ctrl" -i sta0 bssid 0 "$ROOT_BSSID" | grep -qx OK
printf 'boot=%s sta=%s root_bssid=%s pinned=true\n' "$BOOT" "$STA" "$ROOT_BSSID" > "$O/identity"
restore() {
	hostapd_cli -p "$D/wr-root.ctrl" -i ap0 enable >/dev/null 2>&1 || true
	hostapd_cli -p "$D/wr-relay.ctrl" -i ap0 enable >/dev/null 2>&1 || true
}
finish() {
	restore
	sh /root/client-roam.sh down
}
trap finish EXIT
trap 'exit 1' HUP INT TERM
ip netns exec wr-root /tmp/wmeshd-field-arm64 predict-sample \
  -interface ap0 -peer "$STA" -model /tmp/synthetic.bundle \
  -samples 24 -continue-on-missing > "$O/rf.jsonl" 2> "$O/rf.err" &
RF_PID=$!
ip netns exec wr-client /tmp/t2-probe-field-arm64 \
  -source 198.18.40.2 -target 198.18.40.1 \
  -interval 100ms -duration 48s -wait 1s -output "$O/service.json" \
  > "$O/service.log" 2>&1 &
SERVICE_PID=$!
sleep 18
awk '{printf "disable_uptime_ms=%.0f\n", $1*1000}' /proc/uptime >> "$O/identity"
hostapd_cli -p "$D/wr-relay.ctrl" -i ap0 disable | grep -qx OK
hostapd_cli -p "$D/wr-root.ctrl" -i ap0 disable | grep -qx OK
sleep 5
awk '{printf "enable_uptime_ms=%.0f\n", $1*1000}' /proc/uptime >> "$O/identity"
restore
wait "$RF_PID"
wait "$SERVICE_PID"

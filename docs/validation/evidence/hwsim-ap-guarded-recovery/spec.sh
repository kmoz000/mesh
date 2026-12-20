#!/bin/sh
set -eu
d=/tmp/vlab-mlo
case "${AP_RECOVERY_BACKEND:-grouped}" in
    grouped|per_member) backend=${AP_RECOVERY_BACKEND:-grouped} ;;
    *) exit 2 ;;
esac
boot=$(cat /proc/sys/kernel/random/boot_id)
pid=$(ps | awk '$0 ~ /hostapd -g \/tmp\/vlab-mlo\/global/ && $0 !~ /awk/ {print $1; exit}')
start=$(awk '{print $22}' /proc/$pid/stat)
ap_phy=$(ip netns exec wm-mlo-ap iw dev mld0 info | sed -n "s/^[[:space:]]*wiphy //p")
fb_info=$(ip netns exec wm-mlo-ap iw dev single0 info)
fb_peer=$(ip netns exec wm-mlo-ap iw dev single0 station dump | sed -n "s/^Station \([^ ]*\).*/\1/p")
fb_index=$(printf "%s\n" "$fb_info" | sed -n "s/^[[:space:]]*ifindex //p")
fb_phy=$(printf "%s\n" "$fb_info" | sed -n "s/^[[:space:]]*wiphy //p")
fb_mac=$(printf "%s\n" "$fb_info" | sed -n "s/^[[:space:]]*addr //p")

l0=$(hostapd_cli -p "$d/ctrl0" -i mld0_link0 raw STATUS | sed -n 's/^link_addr=//p')
l1=$(hostapd_cli -p "$d/ctrl1" -i mld0_link1 raw STATUS | sed -n 's/^link_addr=//p')
cat > "$d/ap-recovery.json" <<JSON
{"control_backend":"$backend","scope":"cameshd_private_mesh_mld","boot_id":"$boot","mld":"mld0","ifindex":2,"phy":$ap_phy,"mac":"02:00:00:00:00:00","leaf_mac":"02:00:00:00:01:00","hostapd_pid":$pid,"hostapd_start_ticks":$start,"hostapd_global":"$d/global","links":[{"id":0,"control":"$d/ctrl0/mld0_link0","config":"$d/0.conf","address":"$l0","frequency_mhz":2412},{"id":1,"control":"$d/ctrl1/mld0_link1","config":"$d/1.conf","address":"$l1","frequency_mhz":2437}],"fallback":{"interface":"single0","ifindex":$fb_index,"phy":$fb_phy,"mac":"$fb_mac","peer_mac":"$fb_peer","bridge":"br-svc","frequency_mhz":2462,"source":"198.18.79.1","target":"198.18.79.2"}}
JSON
chmod 600 "$d/0.conf" "$d/1.conf" "$d/ap-recovery.json"
printf 'owner pid=%s start=%s link0=%s link1=%s\n' "$pid" "$start" "$l0" "$l1"

#!/bin/sh
# Configure an already socket-owned csta88 in the existing QSDK global supplicant.
set -eu
set +x
umask 077
sta=csta88
bssid=${1:-0e:03:7f:12:41:41}
printf '%s\n' "$bssid" | grep -Eq '^[0-9a-f]{2}(:[0-9a-f]{2}){5}$'
key_file=/tmp/ca-native4.sae
ctl() { wpa_cli -i "$sta" "$@" 2>/dev/null | tail -1; }
[ "$(cfg80211tool "$sta" get_wds 2>/dev/null | sed -n 's/.*get_wds://p')" = 1 ]
id=$(ctl add_network)
case "$id" in ''|*[!0-9]*) echo add_network_failed >&2; exit 1;; esac
[ "$(ctl set_network "$id" ssid '"camesh-trial-local"')" = OK ]
[ "$(ctl set_network "$id" key_mgmt SAE)" = OK ]
key=$(cat "$key_file")
case "${#key}" in 48|64) ;; *) exit 1;; esac
printf 'SET_NETWORK %s sae_password "%s"\nQUIT\n' "$id" "$key" | wpa_cli -i "$sta" >/dev/null 2>&1
unset key
[ "$(ctl set_network "$id" ieee80211w 2)" = OK ]
[ "$(ctl set_network "$id" pairwise CCMP)" = OK ]
[ "$(ctl set_network "$id" group CCMP)" = OK ]
[ "$(ctl set_network "$id" multi_ap_backhaul_sta 1)" = OK ]
[ "$(ctl set_network "$id" bssid "$bssid")" = OK ]
[ "$(ctl set_network "$id" scan_freq 5745)" = OK ]
[ "$(ctl set_network "$id" freq_list 5745)" = OK ]
[ "$(ctl set sae_pwe 1)" = OK ]
[ "$(ctl get sae_pwe)" = 1 ]
[ "$(ctl enable_network "$id")" = OK ]
i=0
while [ "$i" -lt 25 ]; do
 if wpa_cli -i "$sta" status 2>/dev/null | grep -qx 'wpa_state=COMPLETED'; then break; fi
 sleep 1
 i=$((i+1))
done
wpa_cli -i "$sta" status | grep -E '^(wpa_state|bssid|freq|key_mgmt|address)='
iw dev "$sta" info | grep -E '(type|4addr|channel)'
[ "$i" -lt 25 ] || exit 1

# Sourced after real A/B -> C associations by cohosted-parents.sh on a
# dedicated hwsim guest. Only the QSDK CSA checks are replaced here.
apd=/tmp/camesh-split-wds-ap
[ -d "$apd" ] && [ -x "$apd/leaf-hold" ] && [ -x "$apd/leaf-guard" ] && [ ! -e "$apd/state" ]
umask 077; mkdir -m 700 "$apd/state"
printf '1\n' >"$apd/front-service"; cp /root/bhpsk "$apd/sae"; chmod 600 "$apd/sae"
cat /proc/sys/kernel/random/boot_id >"$apd/state/boot"
echo "$(( $(cut -d. -f1 /proc/uptime)+90 ))" >"$apd/state/deadline"
printf 'ifname=%s\nfive_ifname=%s\nfive_bssid=%s\n' "$root_low" "$root_high" "$(rolecmd C cat "/sys/class/net/$root_high/address")" >"$apd/ready"
if [ -n "${CA_LEAF_RADIO_POLICY:-}" ]; then
	case "$CA_LEAF_RADIO_POLICY" in 1|0) ;; *) exit 2;; esac
	policy="$apd/state/independent5"; mkdir -m 700 "$policy"
	rolecmd C iw phy "$q_leaf" interface add ath1 type __ap addr 02:ca:77:42:00:2c
	printf '%s %s %s %s %s %s\n' "$(cat /proc/sys/kernel/random/boot_id)" "$(rolecmd C cat /sys/class/net/ath1/ifindex)" "$(rolecmd C cat /sys/class/net/ath1/address)" "${q_leaf#phy}" "$root_high" "$(rolecmd C cat "/sys/class/net/$root_high/ifindex")" >"$policy/identity"
	ln "$policy/identity" "$policy/active"
	# Only QSDK's private parameter is stubbed. Mounts stay inside role C.
	mkdir "$policy/original" "$policy/view"
	rolecmd C mount --bind /usr/sbin "$policy/original"
	for bin in /usr/sbin/*; do ln -s "$policy/original/${bin##*/}" "$policy/view/${bin##*/}"; done
	[ ! -e "$policy/view/cfg80211tool.1" ]
	cat >"$policy/view/cfg80211tool.1" <<TOOL
#!/bin/sh
[ "\$#" = 11 ] && [ "\$1" = -i ] && [ "\$3 \$4 \$5 \$6 \$7 \$8 \$9 \${10} \${11}" = '-f /lib/wifi/qcacommands_vap.xml -h none --START_CMD --get_athnewind --RESPONSE --get_athnewind --END_CMD' ] || exit 2
echo "\$2" >>"$policy/reads"
printf '%s get_athnewind:%s\n' "\$2" "$CA_LEAF_RADIO_POLICY"
TOOL
	chmod 700 "$policy/view/cfg80211tool.1"
	rolecmd C mount --bind "$policy/view" /usr/sbin
fi
root_endpoint=$(ip netns pids cap4E | head -1)
[ -n "$root_endpoint" ]
host E ip link set endp name ca-c-end
cat >"$apd/guard" <<CHECK
DUAL_WDS_TEST_SOURCE_ONLY=1
. "$apd/guard.source"
br=br-c
peer_net(){ nsenter -t "$root_endpoint" -n "\$@"; }
hostapd_cli(){
	case "\$2" in /var/run/hostapd-wifi0) shift 2; command hostapd_cli -p /var/run/hostapd-$q_up "\$@";;
	/var/run/hostapd-wifi1) shift 2; command hostapd_cli -p /var/run/hostapd-$b_up_phy "\$@";;
	*) command hostapd_cli "\$@";; esac
}
pair_live(){
	hostapd_cli -p /var/run/hostapd-$q_up -i $root_low sta $a_sta | grep '^flags=' | grep -F '[AUTHORIZED]' | grep -F '[WDS]' | grep -F '[MFP]' >/dev/null &&
	hostapd_cli -p /var/run/hostapd-$b_up_phy -i $root_high sta $b_sta | grep '^flags=' | grep -F '[AUTHORIZED]' | grep -F '[WDS]' | grep -F '[MFP]' >/dev/null
}
if [ "\${1:-}" = leaf-verify ]; then shift; verify_leaf "\$@"; fi
CHECK
chmod 700 "$apd/guard"
host E ip addr add 198.18.56.1/30 dev ca-c-end
# The newer guest has fractional sleep but its BusyBox omits QSDK's usleep.
if ! command -v usleep >/dev/null; then
	cat >"$apd/usleep" <<'TIMER'
#!/bin/sh
case "$1" in 1) :;; 100000) sleep .1;; 300000) sleep .3;; *) exit 2;; esac
TIMER
	chmod 700 "$apd/usleep"
fi
leafcmd(){ rolecmd C env PATH="$apd:$PATH" "$apd/leaf-guard" "$@"; }
leafcmd start "$a_bss" "$b_bss" 38
await_leaf(){
	for i in $(seq 100); do [ ! -e "$apd/state/leaf/stop" ] || { cat "$apd/state/leaf/holder.log"; return 1; }; [ ! -f "$apd/state/leaf/$1" ] || return 0; sleep .1; done
	cat "$apd/state/leaf/holder.log" "$apd/state/leaf/watch.log"; return 1
}
await_leaf identity
read -r lm em <"$apd/state/leaf/identity"
rolecmd C iw dev cawds26 link | grep -Fx 'Not connected.'
leafcmd join
if [ "${CA_LEAF_RADIO_POLICY:-}" = 0 ]; then
	waitcmd 40 test -f "$apd/state/leaf/restored"
	grep -F 'independent repeater mode unverified on ath1' "$apd/state/leaf/holder.log"
	[ ! -e "$apd/state/leaf/a-service" ]; echo shared_policy_disabled_join_refused; return 0
fi
for row in "a A $a_vif $root_low" "b B $b_vif $root_high"; do
	set -- $row; phase=$1 parent=$2 front=$3 upstream=$4
	[ "$phase" = a ] || leafcmd move
	await_leaf "$phase-service"
	authorized "$parent" "$p_front" "$front" "$lm"
	upsta=$a_sta; [ "$phase" = a ] || upsta=$b_sta
	rolecmd C /bin/sh "$apd/guard" leaf-verify "$phase" "$upsta" "$em"
	host E ip route get 198.18.56.2 from 198.18.56.1 | grep -F 'dev ca-c-end'
	host E ping -I 198.18.56.1 -c2 -i .2 -W1 198.18.56.2 | grep '0% packet loss'
	host E ip -4 neigh show 198.18.56.2 | grep -F "$em"
	host Q bridge fdb show br br-c | awk -v mac="$em" -v p="$upstream.sta" '$1==mac && index($3,p)==1 && /master br-c/ {n++; print} END{exit n!=1}'
done
if rolecmd C /bin/sh "$apd/guard" leaf-verify a "$a_sta" "$em"; then echo wrong_parent_accepted; exit 1; fi
echo stale_parent_path_rejected
cat "$apd/state/leaf/holder.log"
if [ -f "$apd/record-handoff" ]; then await_leaf handoff.json; fi
if [ "${CA_LEAF_RADIO_POLICY:-}" = 1 ]; then
	for n in ath1 "$root_high" cawds26; do [ "$(grep -Fxc "$n" "$policy/reads")" -eq 3 ]; done
	echo shared_policy_read_on_all_three_vifs_before_each_transition
fi
# Freeze the foreground worker; only the independent watchdog can restore.
read -r lp ticks <"$apd/state/leaf/worker"
[ "$(awk '{print $22}' "/proc/$lp/stat")" = "$ticks" ]
kill -STOP "$lp"; leafcmd stop
waitcmd 80 test -f "$apd/state/leaf/restored"
for n in cawds26 br-l24w ca-l-port; do rolecmd C test ! -e "/sys/class/net/$n"; done
authorized C "$q_up" "$root_low" "$a_sta"; authorized C "$b_up_phy" "$root_high" "$b_sta"
echo leaf_stopped_with_foreground_frozen_both_upstreams_still_authorized

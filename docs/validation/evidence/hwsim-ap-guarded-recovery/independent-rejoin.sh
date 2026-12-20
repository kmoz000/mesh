#!/bin/sh
# Disposable fixed-BSSID up-host fixture with spec.sh already run. The shim
# holds one real standby ping so a separately controlled AP/STA rejoin happens
# at the exact point between the supervisor's observation and its command.
set -eu
stage=${1:?private directory containing candidate cameshd}
phase=${2:?locked or after-enable}
expect=${3:-preserve}
case "$expect" in preserve|previous-reset) ;; *) exit 2;; esac
case "$phase" in locked|after-enable) ;; *) exit 2;; esac
d=/tmp/vlab-mlo
trial="$stage/$phase"
guard="$d/guard-$phase-$expect"
mkdir -m 700 "$trial"
mkdir -m 700 "$trial/bin"
hap() { id=$1; shift; hostapd_cli -p "$d/ctrl$id" -i "mld0_link$id" raw "$@"; }
wpa() { wpa_cli -p "$d/sta" -i mld0 "$@"; }
sta() { ip netns exec wm-mlo-sta "$@"; }
protected() {
    id=$1
    peer=$(hap "$id" STA-FIRST)
    [ "$(echo "$peer" | head -1)" = 02:00:00:00:01:00 ] || return 1
    echo "$peer" | grep '^flags=' | grep -F '[AUTHORIZED]' | grep -F '[MFP]' >/dev/null
}
expected_association() {
    protected 0 || return 1
    wpa status | grep -qx wpa_state=COMPLETED || return 1
    ip netns exec wm-mlo-ap iw dev mld0 station dump | grep -q "authorized:.*yes" || return 1
    protected 1
}
cat > "$trial/bin/ping" <<'PING'
#!/bin/sh
set -eu
if [ -f "$GUARD/ready" ] && [ ! -e "$TRIAL/release" ]; then
    state=$(hostapd_cli -p /tmp/vlab-mlo/ctrl1 -i mld0_link1 raw STATUS | sed -n 's/^state=//p')
    if [ "$PHASE" = locked ] || [ "$state" = ENABLED ]; then
        echo "$state" > "$TRIAL/held"
        for i in $(seq 1 120); do [ ! -e "$TRIAL/release" ] || break; sleep .05; done
        [ -e "$TRIAL/release" ] || exit 1
    fi
fi
exec /usr/bin/ping "$@"
PING
chmod 700 "$trial/bin/ping"
expected_association
hap 1 DISABLE | grep -qx OK
ip netns exec wm-mlo-ap env PATH="$trial/bin:$PATH" GUARD="$guard" TRIAL="$trial" PHASE="$phase" \
    "$stage/cameshd" root-ap mlo-recover -spec "$d/ap-recovery.json" -guard "$guard" -duration 20s > "$trial/controller.log" 2>&1 &
pid=$!
trap 'touch "$trial/release"' EXIT
for i in $(seq 1 100); do [ ! -f "$trial/held" ] || break; sleep .05; done
state=$(cat "$trial/held")
echo "phase=$phase held_member_1=$state"
if [ "$phase" = locked ]; then
    [ "$state" = DISABLED ]
    hap 1 ENABLE | grep -qx OK
else
    [ "$state" = ENABLED ]
fi
# The independent fixture deliberately resets and rejoins the controlled pair.
# These are the only harness AP mutations; take the continuity baseline AFTER them.
wpa disconnect | grep -qx OK
hap 0 DISABLE_MLD | grep -qx OK
hap 0 ENABLE_MLD | grep -qx OK
wpa select_network 0 | grep -qx OK
for i in $(seq 1 80); do expected_association && break; sleep .05; done
expected_association
sta /root/source-tcp 198.18.78.2 198.18.87.1:8080 vlab | grep 'HTTP/1.0 200'
before=$(grep -c 'AP-DISABLED' "$d/ap.log")
sta ip route get 198.18.87.1 from 198.18.78.2 | grep "dev mld0 "
sta /root/t2-probe -source 198.18.78.2 -target 198.18.87.1 -interval 25ms -duration 2s -output "$trial/service.json" > "$trial/service.log" 2>&1 &
probe=$!
sleep .1
touch "$trial/release"
wait "$pid"
cat "$trial/controller.log"
wait "$probe"
after=$(grep -c 'AP-DISABLED' "$d/ap.log")
echo "AP-DISABLED count before release=$before after=$after"
sent=$(jsonfilter -i "$trial/service.json" -e '@.sent')
received=$(jsonfilter -i "$trial/service.json" -e '@.received')
echo "primary ICMP received=$received sent=$sent"
if [ "$expect" = previous-reset ]; then
    grep -qx owned_mld_members_reset_verified "$trial/controller.log"
    [ "$after" -gt "$before" ]
    exit 0
fi
grep -qx owned_mld_protected_pair_preserved "$trial/controller.log"
[ "$before" = "$after" ]
[ "$sent" -gt 0 ]
[ "$received" -eq "$sent" ]
expected_association
test -f "$guard/disarm"
for mask in valid_links active_links; do
    v=$(cat "/sys/kernel/debug/ieee80211/$(cat "$d/wm-mlo-sta.phy")/netdev:mld0/$mask")
    echo "$mask=$v"; [ "$v" = 0x3 ]
done
sta /root/source-tcp 198.18.78.2 198.18.87.1:8080 vlab | grep 'HTTP/1.0 200'

#!/bin/sh
# Guarded T2 trial only: reserve two DOWN MLD station members. Never delete
# the retained parent, tune a radio, start a supplicant, or transmit.
set -eu
set +x
umask 077

stage=${WMESH_MLD_STAGE:-/tmp/camesh-private-mld-members}
sys=${WMESH_SYS_ROOT:-/sys}
boot_file=${WMESH_BOOT_ID_FILE:-/proc/sys/kernel/random/boot_id}
up_file=${WMESH_UPTIME_FILE:-/proc/uptime}
self=$stage/guard
holder=${WMESH_MLD_HOLDER:-$(dirname "$0")/t2-private-mld-hold.bin}
parent=wmbhmld0
fallback=wmbhsta0
five=cml5
six=cml6
source_ip=10.98.98.2
peer_ip=10.98.98.1

fail() { echo "private_mld: $*" >&2; exit 1; }
uptime() { cut -d' ' -f1 "$up_file" | cut -d. -f1; }
boot() { cat "$boot_file"; }
net() { printf '%s/class/net/%s' "$sys" "$1"; }
value() { cat "$stage/$1"; }
iface() { [ -d "$(net "$1")" ]; }
phy() { cat "$(net "$1")/phy80211/name" 2>/dev/null; }
ifindex() { cat "$(net "$1")/ifindex"; }
mac() { cat "$(net "$1")/address"; }
status() { wpa_cli -g /var/run/wpa_supplicantglobal raw "IFNAME=$fallback STATUS"; }
field() { printf '%s\n' "$1" | sed -n "s/^$2=//p" | head -1; }
cmds() { wpa_cli -g /var/run/wpa_supplicantglobal raw INTERFACES; }
valid_mac() { printf '%s' "$1" | grep -Eq '^([[:xdigit:]]{2}:){5}[[:xdigit:]]{2}$'; }
valid_name() { printf '%s' "$1" | grep -Eq '^[A-Za-z0-9_-]{1,32}$'; }
valid_path() { case "$1" in /tmp/*) case "$1" in *..*) return 1;; esac; printf '%s' "$1" | grep -Eq '^/tmp/[A-Za-z0-9_./-]+$';; *) return 1;; esac; }
stamp() { printf '%s:%s:%s' "$(ifindex "$1")" "$(mac "$1")" "$(phy "$1")"; }
pid_ticks() { sed 's/^.*) //' "/proc/$1/stat" 2>/dev/null | awk '{print $20}'; }
is_owned() { [ -f "$stage/owner" ] && [ "$(value boot_id)" = "$(boot)" ]; }
member_match() {
    n=$1
    [ -r "$stage/$n.identity" ] || return 1
    iface "$n" && [ "$(stamp "$n")" = "$(value "$n.identity")" ] || return 1
    [ "$(readlink -f "$(net "$n")/master" 2>/dev/null)" = "$(readlink -f "$(net "$parent")")" ] || return 1
    [ -e "$(net "$parent")/lower_$n" ] || return 1
    iw dev "$n" info | grep -q 'type managed' || return 1
    [ "$(( $(cat "$(net "$n")/flags") & 1 ))" -eq 0 ] || return 1
    iw dev "$n" link | grep -q '^Not connected\.' || return 1
    ! cmds | grep -qx "$n" || return 1
}
member_idle() { ! iface "$1" || iw dev "$1" link 2>/dev/null | grep -q '^Not connected\.'; }
fallback_ok() {
    iface "$fallback" && [ "$(stamp "$fallback")" = "$(value fallback.identity)" ] || return 1
    s=$(status)
    [ "$(field "$s" wpa_state)" = COMPLETED ] && [ "$(field "$s" ssid)" = "$(value fallback.ssid)" ] || return 1
    [ "$(field "$s" bssid)" = "$(value fallback.bssid)" ] && [ "$(field "$s" freq)" = "$(value fallback.freq)" ] || return 1
    ip -4 route get "$peer_ip" from "$source_ip" | grep -q "dev $fallback" || return 1
    ping -I "$source_ip" -c 1 -W 1 "$peer_ip" >/dev/null || return 1
}
parent_ok() {
    iface "$parent" && [ "$(stamp "$parent")" = "$(value parent.identity)" ] || return 1
    [ ! -e "$(net "$parent")/master" ] || return 1
    ! cmds | grep -qx "$parent" || return 1
    [ -z "$(ip -4 addr show dev "$parent" | grep 'inet ' || true)" ] || return 1
}
reserved_phy() {
    want=$1 expected=$2
    for d in "$sys"/class/net/*; do
        [ -r "$d/phy80211/name" ] || continue
        [ "$(cat "$d/phy80211/name")" = "$want" ] || continue
        n=${d##*/}
        [ "$n" = "$five" ] || [ "$n" = "$six" ] || {
            info=$(iw dev "$n" info) || return 1
            if printf '%s\n' "$info" | grep -q 'type managed'; then return 1; fi
            if printf '%s\n' "$info" | grep -q 'type AP'; then
                f=$(printf '%s\n' "$info" | sed -n 's/.*(\([0-9][0-9]*\) MHz).*/\1/p' | head -1)
                [ "$f" = "$expected" ] || return 1
            fi
        }
    done
}
preflight() {
    [ "$(id -u)" = 0 ] || fail root_required
    [ -d "$sys/class/ieee80211/mld-phy0" ] || fail no_mld_phy
    iface "$parent" && iface "$fallback" || fail missing_retained_parent_or_fallback
    [ ! -e "$(net "$parent")/master" ] || fail bridged_parent
    [ ! -e "$(net "$five")" ] && [ ! -e "$(net "$six")" ] || fail member_name_occupied
    [ "$(phy ath1)" = phy2 ] && [ "$(phy ath3)" = phy4 ] && [ "$(phy "$fallback")" = phy3 ] || fail wrong_radios
    [ "$(cat "$(net wifi1)/mldphy_name")" = mld-phy0 ] && [ "$(cat "$(net wifi3)/mldphy_name")" = mld-phy0 ] || fail different_mld_parent
    [ "$(readlink -f "$(net "$parent")/phy80211")" = "$(readlink -f "$sys/class/ieee80211/mld-phy0")" ] || fail wrong_parent_phy
    [ -z "$(ip -4 addr show dev "$parent" | grep 'inet ' || true)" ] || fail parent_has_address
    ! cmds | grep -Eq "^($parent|$five|$six)$" || fail supplicant_owns_parent_or_member
    [ "$(field "$(status)" wpa_state)" = COMPLETED ] || fail fallback_disconnected
    ip -4 route get "$peer_ip" from "$source_ip" | grep -q "dev $fallback" || fail fallback_route
    ping -I "$source_ip" -c 1 -W 1 "$peer_ip" >/dev/null || fail fallback_probe
    reserved_phy phy2 "$freq5" && reserved_phy phy4 "$freq6" || fail occupied_or_mismatched_phy
}
write_receipt() {
    s=$(status)
    fallback_ssid=$(field "$s" ssid)
    fallback_bssid=$(field "$s" bssid)
    fallback_freq=$(field "$s" freq)
    valid_name "$fallback_ssid" || fail unsafe_fallback_ssid
    valid_mac "$fallback_bssid" || fail bad_fallback_bssid
    printf '%s\n' "$fallback_ssid" > "$stage/fallback.ssid"
    printf '%s\n' "$fallback_bssid" > "$stage/fallback.bssid"
    printf '%s\n' "$fallback_freq" > "$stage/fallback.freq"
    stamp "$fallback" > "$stage/fallback.identity"
    cat > "$stage/station.json.tmp" <<EOF
{"boot_id":"$(value boot_id)","sae_file":"$sae","ssid":"$ssid","mld":{"name":"$parent","ifindex":$(ifindex "$parent"),"mac":"$(mac "$parent")"},"members":[{"name":"$five","ifindex":$(ifindex "$five"),"mac":"$(mac "$five")","phy":2,"frequency_mhz":$freq5,"ap_bssid":"$bssid5"},{"name":"$six","ifindex":$(ifindex "$six"),"mac":"$(mac "$six")","phy":4,"frequency_mhz":$freq6,"ap_bssid":"$bssid6"}],"fallback":{"name":"$fallback","ifindex":$(ifindex "$fallback"),"mac":"$(mac "$fallback")","phy":3,"frequency_mhz":$fallback_freq,"ap_bssid":"$fallback_bssid"},"fallback_ssid":"$fallback_ssid","fallback_source":"$source_ip","fallback_peer":"$peer_ip"}
EOF
    chmod 600 "$stage/station.json.tmp"
    mv "$stage/station.json.tmp" "$stage/station.json"
}
cleanup() {
    is_owned || fail ownership_mismatch
    [ "$(stamp "$parent")" = "$(value parent.identity)" ] || fail parent_changed
    : > "$stage/stop-station"
    i=0
    while [ "$i" -lt 10 ] && { ! member_idle "$five" || ! member_idle "$six"; }; do
        sleep 1; i=$((i+1))
    done
    for n in "$six" "$five"; do
        [ ! -f "$stage/$n.identity" ] || ! iface "$n" || member_match "$n" || fail "foreign_or_changed_member_$n"
    done
    # The holder takes this lock before checking stop-station, and holds
    # it across NEW, recording the receipt, and closing its netlink socket.
    # Killing by pidfd handles a suspended owner without deleting by name.
    (
        exec 8<"$stage/socket.lock"
        i=0; until flock -n 8; do
            (cd "$stage" && ./holder stop) || exit 1
            i=$((i+1)); [ "$i" -le 6 ] || exit 1; sleep 1
        done
        i=0; while [ "$i" -lt 5 ]; do
            if ! iface "$five" && ! iface "$six" &&
                [ ! -e "$(net "$parent")/lower_$five" ] && [ ! -e "$(net "$parent")/lower_$six" ] &&
                [ "$(stamp "$parent")" = "$(value parent.identity)" ]; then exit 0; fi
            i=$((i+1)); sleep 1
        done
        exit 1
    ) || fail holder_or_member_still_present
    : > "$stage/restored"
    rm -f "$stage/owner"
}

case "${1:-}" in
arm)
    [ "$#" -eq 7 ] || fail 'usage: arm SAE_FILE SSID FREQ5 BSSID5 FREQ6 BSSID6'
    sae=$2 ssid=$3 freq5=$4 bssid5=$5 freq6=$6 bssid6=$7
    valid_path "$sae" && valid_name "$ssid" && valid_mac "$bssid5" && valid_mac "$bssid6" || fail invalid_input
    case "$freq5:$freq6" in *[!0-9:]*|'':*) fail invalid_frequency;; esac
    [ "$freq5" -ge 5180 ] && [ "$freq5" -le 5825 ] && [ "$freq6" -ge 5955 ] && [ "$freq6" -le 7115 ] || fail frequency_out_of_band
    [ -f "$sae" ] && [ ! -L "$sae" ] && [ "$(stat -c '%u:%a:%s' "$sae")" = 0:600:65 ] && grep -Eq '^[[:xdigit:]]{64}$' "$sae" || fail bad_sae_file
    [ ! -e "$stage" ] || fail stage_occupied
    [ -f "$holder" ] && [ ! -L "$holder" ] && [ "$(stat -c '%u:%a' "$holder")" = 0:700 ] || fail missing_private_mld_holder
    command -v flock >/dev/null || fail missing_flock
    preflight
    mkdir "$stage"; chmod 700 "$stage"
    [ "$(stat -c '%u:%a' "$stage")" = 0:700 ] || fail unsafe_stage
    cp "$0" "$self"; chmod 700 "$self"
    cp "$holder" "$stage/holder"; chmod 700 "$stage/holder"; : >"$stage/socket.lock"
    boot > "$stage/boot_id"; stamp "$parent" > "$stage/parent.identity"
    printf '%s\n' "$(cat /proc/sys/kernel/random/uuid)" > "$stage/owner"
    echo $(( $(uptime) + 180 )) > "$stage/deadline"
    nohup sh "$self" watch "$(value owner)" > "$stage/watch.log" 2>&1 </dev/null & watcher=$!
    i=0; until [ -r "$stage/watch.pid" ] && [ -r "$stage/watch.start_ticks" ] && [ "$(value watch.pid)" = "$watcher" ] && [ "$(pid_ticks "$watcher")" = "$(value watch.start_ticks)" ] && kill -0 "$watcher"; do
        i=$((i+1)); [ "$i" -le 5 ] || fail watcher_not_ready; sleep 1
    done
    trap 'sh "$self" cleanup >/dev/null 2>&1 || true' EXIT
    (cd "$stage" && exec nohup ./holder hold) >"$stage/holder.log" 2>&1 </dev/null & member_pid=$!
    i=0; until [ -f "$stage/socket.ready" ]; do
        kill -0 "$member_pid" 2>/dev/null || fail member_holder_failed
        i=$((i+1)); [ "$i" -le 8 ] || fail member_holder_timeout; sleep 1
    done
    member_match "$five" && member_match "$six" && parent_ok || fail created_identity_mismatch
    write_receipt
    trap - EXIT
    echo "armed deadline=$(value deadline) receipt=$stage/station.json"
    ;;
watch)
    [ "${2:-}" = "$(value owner)" ] || fail watcher_owner_mismatch
    echo $$ > "$stage/watch.pid"
    pid_ticks $$ > "$stage/watch.start_ticks"
    while [ "$(uptime)" -lt "$(value deadline)" ] && [ ! -f "$stage/restored" ]; do sleep 1; done
    [ -f "$stage/restored" ] && exit 0
    i=0; while [ "$i" -lt 5 ]; do (cleanup) && exit 0; i=$((i+1)); sleep 1; done
    fail timeout_cleanup_failed
    ;;
check)
    is_owned && [ "$(value owner)" != '' ] || fail missing_owner
    [ ! -e "$stage/stop-station" ] && [ "$(( $(value deadline) - $(uptime) ))" -ge 20 ] || fail stopping_or_deadline_too_close
    p=$(value watch.pid)
    kill -0 "$p" 2>/dev/null && [ "$(pid_ticks "$p")" = "$(value watch.start_ticks)" ] || fail watcher_dead_or_reused
    read -r sp st < "$stage/socket.pid"
    [ -f "$stage/socket.ready" ] && [ "$(pid_ticks "$sp")" = "$st" ] && kill -0 "$sp" || fail member_holder_dead
    parent_ok && fallback_ok && member_match "$five" && member_match "$six" || fail identity_or_fallback_changed
    count=0; for d in "$(net "$parent")"/lower_*; do [ -e "$d" ] && count=$((count+1)); done
    [ "$count" -eq 2 ] || fail foreign_parent_slave
    echo "qualified receipt=$stage/station.json deadline=$(value deadline)"
    ;;
cleanup) cleanup; echo restored;;
*) fail 'usage: arm|check|cleanup|watch';;
esac

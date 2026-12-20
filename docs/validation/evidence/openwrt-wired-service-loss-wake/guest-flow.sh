#!/bin/sh
# Disposable OpenWrt guest with two unused virtio Ethernet NICs on a private
# hub and two unused mac80211_hwsim PHYs. Never run on a management NIC.
set -eu
umask 077
bin=${1:?absolute path to candidate cameshd}
wired=${2:?spare virtio client NIC}
peer=${3:?spare virtio peer NIC}
stream=${4:-}
carrier=${WMESH_LAB_CARRIER:-0}
marked=${WMESH_LAB_MARKED_RETURN:-0}
kill_probe=${WMESH_LAB_MARKED_KILL:-0}
case "$kill_probe" in 0) ;; 1|2) test "$marked" = 1 ;; *) exit 2 ;; esac
case "$marked" in 0) ;; 1) test "$carrier" = 1 ;; *) exit 2 ;; esac
case "$carrier" in 0) ;; 1) test -x "$stream" ;; *) exit 2 ;; esac
if [ -n "$stream" ]; then test -x "$stream"; fi
d=$(mktemp -d /tmp/wired-service.XXXXXX)
chmod 700 "$d"
cns=ws-client-$$
pns=ws-peer-$$
c() { ip netns exec "$cns" "$@"; }
p() { ip netns exec "$pns" "$@"; }
for nic in "$wired" "$peer"; do
    [ "$(basename "$(readlink -f "/sys/class/net/$nic/device/driver")")" = virtio_net ]
    [ "$(cat "/sys/class/net/$nic/operstate")" = down ]
    [ ! -e "/sys/class/net/$nic/master" ]
    [ -z "$(ip -o addr show dev "$nic")" ]
    [ -z "$(ip route show table all dev "$nic")" ]
done
[ "$wired" != "$peer" ]
for phy in phy0 phy1; do
    [ "$(basename "$(readlink -f "/sys/class/ieee80211/$phy/device/driver")")" = mac80211_hwsim ]
    [ -z "$(ls "/sys/class/ieee80211/$phy/device/net" 2>/dev/null)" ]
done
old_default=$(ip -4 route show default)
echo "evidence_dir=$d"
ip netns add "$cns"
created_peer=0
cleanup() {
    for ns in "$cns" "$pns"; do
        [ "$ns" != "$pns" ] || [ "$created_peer" = 1 ] || continue
        for pid in $(ip netns pids "$ns"); do kill "$pid" 2>/dev/null || true; done
    done
    sleep .3
    c iw dev sta-service del 2>/dev/null || true
    p iw dev ap-service del 2>/dev/null || true
    for nic in "$wired" "$peer"; do
        if [ "$nic" = "$wired" ]; then ns=$cns; else ns=$pns; fi
        ip netns exec "$ns" ip link set "$nic" down 2>/dev/null || true
    done
    [ "$created_peer" = 0 ] || ip netns del "$pns"
    ip netns del "$cns"
    rm -f "$d/key" "$d/ap.conf" "$d/sta.conf"
    # Physical interfaces return asynchronously when the namespaces are freed.
    for nic in "$wired" "$peer"; do
        i=0
        until [ -e "/sys/class/net/$nic/operstate" ]; do
            i=$((i+1)); [ "$i" -lt 40 ] || return 1; sleep .1
        done
        [ "$(cat "/sys/class/net/$nic/operstate")" = down ]
    done
    test "$(ip -4 route show default)" = "$old_default"
    echo 'Guest cleanup verified: namespaces removed, both spare NICs down, default route preserved'
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
ip netns add "$pns"; created_peer=1
ip link set "$wired" netns "$cns"; ip link set "$peer" netns "$pns"
iw phy phy0 set netns name "$cns"; iw phy phy1 set netns name "$pns"
c iw phy phy0 interface add sta-service type managed
p iw phy phy1 interface add ap-service type managed
# Use a real VLAN on virtio Ethernet; prove both ends of the wire.
c ip link set "$wired" up; p ip link set "$peer" up
c ip link add link "$wired" name svc-wire type vlan id 301
p ip link add link "$peer" name svc-port type vlan id 301
c ip link set svc-wire up; p ip link set svc-port up
c ip link set lo up; p ip link set lo up
p ip link add br-svc type bridge; p ip link set br-svc up
p ip link set svc-port master br-svc
cat > "$d/ap.conf" <<CONF
interface=ap-service
bridge=br-svc
driver=nl80211
ssid=wired-service-lab
hw_mode=g
channel=11
ctrl_interface=$d/ap
sae_pwe=1
wpa=2
wpa_key_mgmt=SAE
wpa_passphrase=guest-only-service-trial
rsn_pairwise=CCMP
ieee80211w=2
CONF
cat > "$d/sta.conf" <<CONF
ctrl_interface=$d/wpa
sae_pwe=1
network={
 ssid="wired-service-lab"
 key_mgmt=SAE
 ieee80211w=2
 scan_freq=2462
 psk="guest-only-service-trial"
}
CONF
p hostapd "$d/ap.conf" > "$d/ap.log" 2>&1 &
c wpa_supplicant -D nl80211 -i sta-service -c "$d/sta.conf" > "$d/sta.log" 2>&1 &
n=0; until c wpa_cli -p "$d/wpa" -i sta-service status 2>/dev/null | grep -q '^wpa_state=COMPLETED'; do
    n=$((n+1)); [ "$n" -lt 80 ]; sleep .1
done
p ip link set ap-service master br-svc
# Independent namespace management route kept throughout.
p ip link add peer-mgmt type veth peer name mgmt0
p ip link set mgmt0 netns "$cns"; p ip link set peer-mgmt up; c ip link set mgmt0 up
p ip addr add 192.0.2.1/30 dev peer-mgmt; c ip addr add 192.0.2.2/30 dev mgmt0
c ip route add default via 192.0.2.1 dev mgmt0
default=$(c ip -4 route show default)
for binding in 'svc-wire 81 211' 'sta-service 82 212'; do
    set -- $binding
    p ip addr add "198.18.$2.1/30" dev br-svc
    c ip addr add "198.18.$2.2/30" dev "$1"
    c ip rule add from "198.18.$2.2/32" priority "$3" table "$3"
    c ip route add "198.18.$2.0/30" dev "$1" table "$3"
    c ip route add 198.18.88.1/32 via "198.18.$2.1" dev "$1" table "$3"
done
p ip addr add 198.18.80.1/30 dev br-svc
p ip addr add 198.18.88.1/32 dev lo
c ip addr add 198.18.80.2/30 dev svc-wire
c ip route add 198.18.88.1/32 via 198.18.80.1 dev svc-wire metric 100
mkdir "$d/www"; echo qualified > "$d/www/index.html"; chmod 755 "$d/www"; chmod 644 "$d/www/index.html"; head -c32 /dev/urandom > "$d/key"
p uhttpd -f -p 198.18.88.1:8080 -h "$d/www" > "$d/http.log" 2>&1 &
p nft add table netdev wired_test
p nft 'add chain netdev wired_test wire { type filter hook ingress device "svc-port" priority 0; policy accept; }'
p nft 'add chain netdev wired_test wifi { type filter hook ingress device "ap-service" priority 0; policy accept; }'
p nft add rule netdev wired_test wifi ip saddr 198.18.80.2 tcp dport 8080 counter
c env WMESH_BACKHAUL_ROUTE_MARKED_RETURN="$marked" WMESH_BACKHAUL_ROUTE_SERVICE=1 WMESH_BACKHAUL_ROUTE_SCOPE=service \
    WMESH_BACKHAUL_ROUTE_WIRED_IF=svc-wire WMESH_BACKHAUL_ROUTE_SINGLE_IF=sta-service \
    WMESH_BACKHAUL_ROUTE_ADDR=198.18.80.2/30 WMESH_BACKHAUL_ROUTE_GW=198.18.80.1 \
    WMESH_BACKHAUL_ROUTE_STANDBY_SOURCE=198.18.82.2 WMESH_BACKHAUL_ROUTE_PRIMARY_SOURCE=198.18.81.2 \
    WMESH_BACKHAUL_ROUTE_SERVICE_TARGET=198.18.88.1:8080 \
    "$bin" agent -net 574d534801020304 -controller-id c0000000000000000000000000000001 \
    -id b0000000000000000000000000000003 -key-file "$d/key" -manage-aps=false \
    -control-interface sta-service -status "$d/status.json" > "$d/agent.log" 2>&1 &
await_event() {
    n=0
    until grep -q "$1" "$d/agent.log"; do n=$((n+1)); [ "$n" -lt 130 ] || { cat "$d/agent.log"; return 1; }; sleep .1; done
}
selected() {
    route=$(c ip route get 198.18.88.1 from 198.18.80.2)
    echo "$route"; echo "$route" | grep -q "dev $1 "
    [ "$(c ip -4 route show default)" = "$default" ]
    c ping -q -c1 -W1 -I 192.0.2.2 192.0.2.1
    c ip route get 198.18.88.1 | grep -q "dev $1 "
    test "$(c wget -O - http://198.18.88.1:8080/index.html)" = qualified
    echo "HTTP payload verified via $1"
}
mark() {
    if [ -n "$stream" ]; then printf '%s %s\n' "$1" "$("$stream" -clock)" >> "$d/marks"; fi
}
await_event baseline_verified
selected svc-wire
if [ "$carrier" = 1 ]; then
    # The QEMU host toggles ONLY the spare client NIC at each marker.
    port=${WMESH_LAB_STREAM_PORT:?}
    p "$stream" -listen -endpoint 198.18.88.1:8081 -count 220 > "$d/server.csv" 2> "$d/server.err" &
    server_pid=$!
    sleep .3
    c "$stream" -endpoint 198.18.88.1:8081 -source "198.18.80.2:$port" -count 220 > "$d/client.csv" 2> "$d/client.err" &
    client_pid=$!
    n=0
    until grep -q '^rx,25,' "$d/server.csv" && grep -q '^rx,25,' "$d/client.csv"; do
        n=$((n+1)); [ "$n" -lt 70 ]; sleep .1
    done
    c ip route add default via 198.18.82.1 dev sta-service metric 100
    default=$(c ip -4 route show default)
    # Same phase of the 250ms poll in every arm. The diagnostic reads
    # the existing health probe and generates no probe or packet.
    c tcpdump -p -nn -c 1 -i svc-wire 'tcp dst port 8080 and tcp[tcpflags] & tcp-syn != 0' > "$d/phase-anchor"
    echo "pre_fault_ns=$("$stream" -clock)"
    echo WAIT_FOR_HOST_CARRIER_DOWN
    n=0
    until [ "$(c cat /sys/class/net/svc-wire/carrier)" = 0 ]; do
        n=$((n+1)); [ "$n" -lt 400 ]; sleep .005
    done
    echo "first_zero_ns=$("$stream" -clock)"
    c ip route del 198.18.88.1/32 via 198.18.80.1 dev svc-wire metric 100 ||
        test -z "$(c ip route show exact 198.18.88.1/32)"
    echo "withdrawal_readback_ns=$("$stream" -clock)"
    echo carrier_zero_and_platform_host_route_withdrawn
    await_event service_verified_on_wireless_fallback
    selected sta-service
    if [ "$marked" = 1 ]; then
        c ip -4 route del table 211 198.18.88.1/32 via 198.18.81.1 dev svc-wire 2>/dev/null ||
            test -z "$(c ip -4 route show table 211 exact 198.18.88.1/32 2>/dev/null)"
        c ip -4 route del table 211 198.18.81.0/30 dev svc-wire 2>/dev/null ||
            test -z "$(c ip -4 route show table 211 exact 198.18.81.0/30 2>/dev/null)"
        test -z "$(c ip -4 route show table 211 2>/dev/null)"
    fi
    echo WAIT_FOR_HOST_CARRIER_UP
    n=0
    until [ "$(c cat /sys/class/net/svc-wire/carrier)" = 1 ]; do
        n=$((n+1)); [ "$n" -lt 100 ]; sleep .1
    done
    if [ "$kill_probe" != 0 ]; then
        # Hold the exact return dial while its private FIB entries are live.
        c nft add table inet marked_kill
        c nft 'add chain inet marked_kill out { type filter hook output priority 0; policy accept; }'
        c nft 'add rule inet marked_kill out ip saddr 198.18.81.2 tcp dport 8080 drop'
        n=0
        until c ip -4 rule show | grep -q fwmark; do
            n=$((n+1)); [ "$n" -lt 250 ]; sleep .05
        done
        actor=; writer=; watcher=
        for process in $(ip netns pids "$cns"); do
            [ "$(readlink /proc/"$process"/exe 2>/dev/null || true)" = "$bin" ] || continue
            mode=$(tr '\000' '\n' < /proc/"$process"/cmdline | sed -n '2p')
            case "$mode" in
                agent) actor=$process ;;
                _wired-probe-guard) writer=$process ;;
                _wired-probe-watch) watcher=$process ;;
            esac
        done
        test -n "$actor"; test -n "$writer"; test -n "$watcher"
        kill -STOP "$writer"
        c ip -4 rule show | grep fwmark
        c ip -4 route show table all | grep onlink
        case "$kill_probe" in
            1) kill -KILL "$actor" "$writer" ;;
            2) kill -KILL "$actor" ;;
        esac
        n=0
        while c ip -4 rule show | grep -q fwmark || c ip -4 route show table all | grep -q onlink; do
            n=$((n+1)); [ "$n" -lt 60 ]; sleep .05
        done
        [ "$(c ip -4 route show default)" = "$default" ]
        if [ "$kill_probe" = 2 ]; then
            test ! -e "/proc/$writer/status" || grep -Eq '^State:[[:space:]]+Z' "/proc/$writer/status"
            echo 'Stopped writer, killed agent only: kernel terminated writer and independent watcher removed both entries'
        else
            echo 'Simultaneous agent and writer SIGKILL: independent watcher removed both entries'
        fi
        exit 0
    fi
    await_event primary_service_verified_after_return
    selected svc-wire
    grep -E 'baseline_verified|wired_carrier_down|observation_error|verified_on_wireless|verified_after_return' "$d/agent.log"
    if [ "$marked" = 1 ]; then
        grep -q '^wired_return_probe_path_pinned$' "$d/agent.log"
        test "$(grep -c '^marked_wired_return_tcp_verified$' "$d/agent.log")" -ge 3
        test -z "$(c ip -4 route show table 211 2>/dev/null)"
        c ip -4 rule show
        if c ip -4 rule show | grep -q 'fwmark'; then exit 1; fi
        if c ip -4 route show table all | grep -q 'onlink'; then exit 1; fi
    fi
    wait "$client_pid"; wait "$server_pid"
    for f in client.csv server.csv; do
        awk -F, '$1=="socket" && $2=="start"{starts++; id=$4; a=$5; b=$6} $1=="rx"{if($2!=++rx)bad=1} $1=="socket" && $2=="end"{ends++; if($4!=id||$5!=a||$6!=b)bad=1} END{exit (bad||rx!=220||starts!=1||ends!=1)}' "$d/$f"
        grep '^socket,' "$d/$f"
    done
    echo 'PASS 220 ordered bidirectional frames on original sockets'
    echo 'PASS carrier recovery with both independent defaults preserved'
    exit 0
fi
if [ -n "$stream" ]; then
    for port in svc-port ap-service; do
        p tcpdump -p -tt -nn -S -l -i "$port" 'tcp port 8081' > "$d/$port.packets" 2> "$d/$port.capture" &
    done
    p "$stream" -listen -endpoint 198.18.88.1:8081 > "$d/server.csv" 2> "$d/server.err" &
    server_pid=$!
    sleep .3
    c "$stream" -endpoint 198.18.88.1:8081 -source 198.18.80.2:53118 > "$d/client.csv" 2> "$d/client.err" &
    client_pid=$!
    n=0
    until grep -q '^rx,25,' "$d/server.csv" && grep -q '^rx,25,' "$d/client.csv"; do
        n=$((n+1)); [ "$n" -lt 70 ] || exit 1; sleep .1
    done
    c nft add table netdev wired_reply
    c nft 'add chain netdev wired_reply wire { type filter hook ingress device "svc-wire" priority 0; policy accept; }'
    mark before_drop
    c nft 'add rule netdev wired_reply wire tcp sport { 8080, 8081 } counter drop'
    p nft 'add rule netdev wired_test wire tcp dport { 8080, 8081 } counter drop'
    mark after_drop
else
    p nft add rule netdev wired_test wire tcp dport 8080 counter drop
fi
# ARP must resolve during the TCP-only fault, on the named primary path.
c ip neigh del 198.18.81.1 dev svc-wire 2>/dev/null || true
c ping -q -c1 -W1 -I 198.18.81.2 198.18.81.1
c ip neigh show 198.18.81.1 dev svc-wire | grep lladdr
c cat /sys/class/net/svc-wire/carrier | grep -x 1
await_event service_verified_on_wireless_fallback
selected sta-service
if [ -n "$stream" ]; then
    # Keep the fault active after the route changes so the original session
    # can retransmit and deliver queued payload before the wire recovers.
    sleep 6
    c nft list table netdev wired_reply > "$d/reply-counters"
fi
p nft list table netdev wired_test | tee "$d/counters"
grep -Eq 'counter packets [1-9][0-9]* bytes .* drop' "$d/counters"
grep -Eq 'ip saddr 198.18.80.2 tcp dport 8080 counter packets [1-9]' "$d/counters"
mark before_clear
p nft flush chain netdev wired_test wire
if [ -n "$stream" ]; then c nft flush chain netdev wired_reply wire; fi
mark after_clear
await_event primary_service_verified_after_return
selected svc-wire
if [ -n "$stream" ]; then
    wait "$client_pid"; wait "$server_pid"
    echo "One bidirectional socket completed both FINs: $d"
fi
cat "$d/agent.log" | grep -E 'baseline_verified|verified_on_wireless|verified_after_return'
echo 'PASS wired TCP loss with fresh ARP and carrier, wireless payload, automatic wired return, management default unchanged'

#!/bin/sh
# Host-side driver for the guarded same-br-lan DHCP trial.
set -eu
set +x
id=${1:-}
case "$id" in ''|*[!a-zA-Z0-9]*) echo invalid_trial_id >&2; exit 2;; esac
[ "${#id}" -le 8 ] || exit 2
[ -n "${SSHPASS:-}" ] || { echo SSHPASS_required >&2; exit 2; }
[ "${WMESH_SAME_VM_QUALIFIED:-}" = YES ] || { echo vm_qualification_required >&2; exit 2; }
root_ip=10.255.255.38; relay_ip=10.255.255.39
root_guard=/tmp/t2-relay-dhcp-lab.sh
relay_guard=/root/t2-same-brlan-dhcp-guard.sh
ssh_opts='-o HostKeyAlgorithms=+ssh-rsa -o PubkeyAcceptedAlgorithms=+ssh-rsa -o KexAlgorithms=+diffie-hellman-group14-sha1 -o ConnectTimeout=5'
scp_opts='-O -o HostKeyAlgorithms=+ssh-rsa -o PubkeyAcceptedAlgorithms=+ssh-rsa -o KexAlgorithms=+diffie-hellman-group14-sha1 -o ConnectTimeout=5'
root_sock="/tmp/wmesh-same-root-$$"
relay_sock="/tmp/wmesh-same-relay-$$"
ssh_root() { ssh -o BatchMode=yes -S "$root_sock" $ssh_opts "root@$root_ip" "$1"; }
ssh_relay() { ssh -o BatchMode=yes -S "$relay_sock" $ssh_opts "root@$relay_ip" "$1"; }
close_masters() {
    ssh -S "$relay_sock" -O exit $ssh_opts "root@$relay_ip" >/dev/null 2>&1 || :
    ssh -S "$root_sock" -O exit $ssh_opts "root@$root_ip" >/dev/null 2>&1 || :
    rm -f "$relay_sock" "$root_sock"
}
root_armed=0
relay_cleaned=0
owner_token=$(openssl rand -hex 8)
relay_owned() {
    ssh_relay "test -f /root/wmesh-same-$id/owner.token && test \"\$(cat /root/wmesh-same-$id/owner.token)\" = $owner_token"
}
cleanup() {
    if [ "$relay_cleaned" = 0 ] && relay_owned >/dev/null 2>&1; then
        if ssh_relay "/bin/sh $relay_guard restore $id" >/dev/null 2>&1; then relay_cleaned=1; fi
    fi
    if [ "$root_armed" = 1 ]; then
        if ssh_root "/bin/sh $root_guard cleanup root $id" >/dev/null 2>&1; then root_armed=0; fi
    fi
}
trap 'cleanup; close_masters' EXIT
trap 'exit 1' HUP INT TERM
sshpass -e ssh -M -N -f -S "$root_sock" $ssh_opts "root@$root_ip"
sshpass -e ssh -M -N -f -S "$relay_sock" $ssh_opts "root@$relay_ip"
root_local=$(cd "$(dirname "$0")" && pwd)/t2-relay-dhcp-lab.sh
relay_local=$(cd "$(dirname "$0")" && pwd)/t2-same-brlan-dhcp-guard.sh
root_hash=$(shasum -a 256 "$root_local" | awk '{print $1}')
relay_hash=$(shasum -a 256 "$relay_local" | awk '{print $1}')
[ "$(ssh_root "sha256sum $root_guard" | awk '{print $1}')" = "$root_hash" ] || { echo root_guard_hash_mismatch >&2; exit 1; }
[ "$(ssh_relay "sha256sum $relay_guard" | awk '{print $1}')" = "$relay_hash" ] || { echo relay_guard_hash_mismatch >&2; exit 1; }
ssh_relay "/bin/sh $relay_guard preflight $id"
ssh_root "/bin/sh $root_guard arm root $id"
root_armed=1
ssh_root "/bin/sh $root_guard apply root $id"
receipt=$(ssh_root "/bin/sh $root_guard deadline root $id")
case "$receipt" in "root_guard_remaining_s="*" trial=$id") ;; *) echo invalid_root_guard_receipt >&2; exit 1;; esac
remaining=${receipt#root_guard_remaining_s=}; remaining=${remaining%% *}
case "$remaining" in ''|*[!0-9]*) echo invalid_root_deadline >&2; exit 1;; esac
checked=$(date -u +%s)
ssh_relay "WMESH_SAME_APPLY=YES WMESH_SAME_OWNER_TOKEN=$owner_token WMESH_ROOT_GUARD_REMAINING_S=$remaining WMESH_ROOT_GUARD_CHECKED_EPOCH=$checked /bin/sh $relay_guard start $id 75"
ssh_relay "/bin/sh $relay_guard check $id"
receipt=$(ssh_root "/bin/sh $root_guard deadline root $id")
case "$receipt" in "root_guard_remaining_s="*" trial=$id") ;; *) echo invalid_root_guard_receipt_after_apply >&2; exit 1;; esac
remaining=${receipt#root_guard_remaining_s=}; remaining=${remaining%% *}
case "$remaining" in ''|*[!0-9]*) echo invalid_root_deadline_after_apply >&2; exit 1;; esac
[ "$remaining" -ge 80 ] || { echo insufficient_root_window_for_60s_trace >&2; exit 1; }
client_trace="/root/wmesh-same-$id/client-probe.json"
root_trace="/tmp/wmesh-same-$id-root-probe.json"
ssh_root "/tmp/t2-probe-routed-arm64 -source 10.98.98.1 -target 192.168.201.10 -interval 100ms -duration 60s -wait 1s -output $root_trace" &
root_probe_pid=$!
ssh_relay "ip netns exec vs$id /tmp/t2-probe-routed-arm64 -source 192.168.201.10 -target 10.98.98.1 -interval 100ms -duration 60s -wait 1s -output $client_trace"
wait "$root_probe_pid"
ssh_relay "/bin/sh $relay_guard check $id"
ssh_root "/bin/sh $root_guard verify root $id"
out="build/t2-same-brlan-$id"
mkdir -p "$out"
cleanup
ssh_relay "/bin/sh $relay_guard restored $id"
ssh_root "test -z \"\$(ip -4 route show 192.168.201.0/24)\""
scp $scp_opts -o BatchMode=yes -o ControlPath="$relay_sock" "root@$relay_ip:$client_trace" "$out/client-probe.json"
scp $scp_opts -o BatchMode=yes -o ControlPath="$root_sock" "root@$root_ip:$root_trace" "$out/root-probe.json"
scp $scp_opts -o BatchMode=yes -o ControlPath="$relay_sock" "root@$relay_ip:/root/wmesh-same-$id/dhcp.pcap" "$out/dhcp.pcap"
scp $scp_opts -o BatchMode=yes -o ControlPath="$relay_sock" "root@$relay_ip:/root/wmesh-same-$id/dhcp-server-packets.txt" "$out/dhcp-server-packets.txt"
scp $scp_opts -o BatchMode=yes -o ControlPath="$relay_sock" "root@$relay_ip:/root/wmesh-same-$id/dhcp-client-packets.txt" "$out/dhcp-client-packets.txt"
scp $scp_opts -o BatchMode=yes -o ControlPath="$relay_sock" "root@$relay_ip:/root/wmesh-same-$id/lease.result" "$out/lease.result"
python3 "$(dirname "$0")/t2-same-brlan-check-traces.py" "$out/client-probe.json" "$out/root-probe.json" 60 > "$out/trace-summary.json"
scp $scp_opts -o BatchMode=yes -o ControlPath="$relay_sock" "root@$relay_ip:/root/wmesh-same-$id/timeline" "$out/relay-timeline.txt"
scp $scp_opts -o BatchMode=yes -o ControlPath="$relay_sock" "root@$relay_ip:/root/wmesh-same-$id/events" "$out/relay-events.txt"
ssh_relay "date -u; cat /proc/sys/kernel/random/boot_id; ip -o -4 addr show dev br-lan; ip -o -4 addr show dev wmbhsta0; ip netns list; ip -4 route show 192.168.201.0/24; sha256sum /etc/config/network /etc/config/dhcp /usr/sbin/wmeshd; grep -F 'dhcp-range=set:lan,192.168.200.' /var/etc/dnsmasq.conf.cfg01411c; wpa_cli -p /var/run/wpa_supplicant -i wmbhsta0 status; ps | grep '[d]nsmasq'; ls /etc/wmesh-same.active /etc/rc.d/S14wmesh-same-restore /etc/rc.d/S95wmesh-same-verify 2>&1 || :; iptables -C INPUT -i br-lan -p udp -s 0.0.0.0/32 -d 255.255.255.255/32 --sport 68 --dport 67 -j ACCEPT 2>&1 || :; iptables -C FORWARD -i br-lan -o wmbhsta0 -s 192.168.201.10/32 -d 10.98.98.1/32 -j ACCEPT 2>&1 || :; iptables -C FORWARD -i wmbhsta0 -o br-lan -s 10.98.98.1/32 -d 192.168.201.10/32 -j ACCEPT 2>&1 || :" > "$out/relay-postcleanup.txt"
ssh_root "date -u; cat /proc/sys/kernel/random/boot_id; ip -o -4 addr show dev br-lan; ip -4 route show 192.168.201.0/24; sha256sum /etc/config/network /etc/config/dhcp /usr/sbin/wmeshd; ls /tmp/wmesh-dhcp-root-$id /tmp/t2-relay-dhcp.active 2>&1 || :" > "$out/root-postcleanup.txt"
ssh_relay "/bin/sh $relay_guard restored $id"
ssh_relay "test ! -e /etc/wmesh-same.active && test -z \"\$(ip -4 route show 192.168.201.0/24)\" && ! ip netns list | grep -q '^vs$id ' && ip -o -4 addr show dev br-lan | grep -q 'inet 192.168.200.2/24' && ! ip -o -4 addr show dev br-lan | grep -q 'inet 192.168.201.1/24' && ! iptables -C INPUT -i br-lan -p udp -s 0.0.0.0/32 -d 255.255.255.255/32 --sport 68 --dport 67 -j ACCEPT 2>/dev/null && ! iptables -C FORWARD -i br-lan -o wmbhsta0 -s 192.168.201.10/32 -d 10.98.98.1/32 -j ACCEPT 2>/dev/null && grep -Fq 'dhcp-range=set:lan,192.168.200.127,192.168.200.251' /var/etc/dnsmasq.conf.cfg01411c"
ssh_root "test -z \"\$(ip -4 route show 192.168.201.0/24)\""
trap - EXIT HUP INT TERM
close_masters
echo "trial_complete=$id evidence=$out cleanup=verified"

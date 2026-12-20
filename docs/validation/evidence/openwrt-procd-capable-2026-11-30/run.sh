#!/bin/sh
set -eu
umask 077
p=$(pwd -P)
case "$p" in /tmp/ca-procd.??????) ;; *) exit 2;; esac
for f in /etc/config/wmesh /etc/init.d/wmeshd /usr/sbin/cameshd /etc/wmeshd /tmp/wmesh-state.txt /tmp/wmesh-status.json; do [ ! -e "$f" ] && [ ! -L "$f" ] || exit 3; done
cleanup(){
 /etc/init.d/wmeshd stop 2>/dev/null || :
 uci -q revert wmesh || :
 rm -f /usr/sbin/cameshd /etc/init.d/wmeshd /etc/config/wmesh /etc/wmeshd/agents.txt /tmp/wmesh-state.txt /tmp/wmesh-status.json
 rmdir /etc/wmeshd
}
trap cleanup EXIT
chmod 700 cameshd
ln -s "$p/cameshd" /usr/sbin/cameshd
cp init /etc/init.d/wmeshd
chmod 755 /etc/init.d/wmeshd
cp config /etc/config/wmesh
mkdir -m700 /etc/wmeshd
peer=b0000000000000000000000000000003
key=$(head -c32 /dev/urandom | hexdump -ve '1/1 "%02x"')
printf '%s 1 %s\n' "$peer" "$key" >/etc/wmeshd/agents.txt
printf '{"boot_id":"%s","stations":[{"node_id":"%s","station_mac":"02:11:22:33:44:55"}]}\n' "$(cat /proc/sys/kernel/random/boot_id)" "$peer" >"$p/bindings"
uci set wmesh.global.enabled=1
uci set wmesh.global.role=root
uci set wmesh.global.net=574d534801020304
uci set wmesh.global.id=c0000000000000000000000000000001
uci set wmesh.global.parent_station_bindings="$p/bindings"
start_check(){
 expected=$1
 /etc/init.d/wmeshd start
 sleep 3
 instance=$(ubus call service list '{"name":"wmeshd"}')
 pid=$(echo "$instance" | jsonfilter -e '@.wmeshd.instances.instance1.pid')
 test -n "$pid" && test -r "/proc/$pid/cmdline"
 argv=$(tr '\000' ' ' < "/proc/$pid/cmdline")
 case "$argv" in *-auto-parent-experimental*) actual=auto;; *) actual=off;; esac
 printf 'test=%s expected=%s actual=%s pid=%s argv=%s\n' "$2" "$expected" "$actual" "$pid" "$argv"
 test "$actual" = "$expected"
 /etc/init.d/wmeshd stop
 sleep 1
}
test "$(uci get wmesh.global.parent_mode)" = capable
start_check auto boot-bound-profile
printf '{}\n' > "$p/bindings"
start_check off invalid-profile

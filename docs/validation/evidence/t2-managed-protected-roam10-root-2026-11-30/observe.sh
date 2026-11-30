set -eu
here=$(pwd -P)
case "$here" in /tmp/camesh-roam-root.??????) ;; *) exit 2;; esac
[ "$(stat -c '%u:%a' "$here")" = 0:700 ]
sh invite setup > neighbors
: > btm-events
cat > action <<'ACTION'
#!/bin/sh
case "$2" in AP-STA-*|BSS-TM-RESP*|BEACON-RESP-RX*) printf '%s %s %s %s\n' "$(cut -d' ' -f1 /proc/uptime)" "$1" "$2" "$3" >> btm-events;; esac
ACTION
chmod 700 action
pids=''
trap 'for pid in $pids; do [ "$(readlink /proc/$pid/cwd)" = "$here" ] && kill "$pid" 2>/dev/null || :; done; wait' EXIT
for side in a b; do
    iface=$(sed -n 's/^ENDPOINT iface=\([^ ]*\).*/\1/p' "$side.log")
    cfg=$(grep -lxF "interface=$iface" wmesh-bss-*/hostapd.conf)
    sock="$here/${cfg%/*}/ctrl"
    hostapd_cli -p "$sock" -i "$iface" -a "$here/action" > "$side.observe" 2>&1 &
    pids="$pids $!"
    tcpdump -p -e -nn -tt -S -l -s 100 -i "$iface" 'host 198.18.88.2 and host 198.18.88.1 and tcp port 5201 and tcp[tcpflags] & tcp-syn != 0' > "$iface.packets" 2>"$side.capture" &
    pids="$pids $!"
done
sleep 1
for pid in $pids; do kill -0 "$pid"; done
echo observer_ready
i=0
while [ ! -e stop-observer ] && [ "$i" -lt 1650 ]; do
    { cut -d' ' -f1 /proc/uptime; sh invite inspect; } >> assoc
    usleep 200000
    i=$((i+1))
done

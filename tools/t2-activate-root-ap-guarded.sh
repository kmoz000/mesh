#!/bin/sh
# Activate the exact root AP payload from a staged release while an existing
# candidate12 timer and boot rollback guard is armed. Root T2 only.
set -eu
archive=${ARCHIVE:?set ARCHIVE to the staged release tarball}
archive_sha=${ARCHIVE_SHA256:?set ARCHIVE_SHA256 to its expected SHA-256}
save_dir=${SAVE_DIR:?set SAVE_DIR to the armed guard snapshot directory}
guard=${GUARD_SCRIPT:-/root/t2-candidate12-rollback-guard.sh}
case "$save_dir" in /root/wmeshd-candidate12-*) ;; *) echo 'invalid guard directory' >&2; exit 2;; esac
# The interface name and an idle/down state cannot prove this project created
# the vdev. Refuse the activation before any payload or UCI change if the
# fallback interface already exists, regardless of its apparent state.
net_root=${WMESH_NET_ROOT:-/sys/class/net}
if [ -e "$net_root/wmbh1" ] || [ -L "$net_root/wmbh1" ]; then
    echo 'wmbh1 already exists; refusing to replace an interface without ownership proof' >&2
    exit 2
fi
[ "$(uci -q get wmesh.global.role)" = root ] || { echo 'root role required' >&2; exit 2; }
[ "$(cat /etc/wmeshd-candidate12-rollback.active 2>/dev/null)" = "root $save_dir" ] || {
    echo 'matching timer and boot guard required' >&2; exit 2;
}
[ -f "$save_dir/guard.ready" ] && [ -f "$save_dir/snapshot.ready" ] &&
    [ -f "$save_dir/ap.running" ] || { echo 'live root AP snapshot required' >&2; exit 2; }
guard_pid=$(cat "$save_dir/guard.pid" 2>/dev/null || :)
case "$guard_pid" in ''|*[!0-9]*) echo 'invalid guard PID' >&2; exit 2;; esac
kill -0 "$guard_pid" 2>/dev/null &&
    [ -e /etc/rc.d/S15wmeshd-candidate12-rollback ] || {
    echo 'timer or boot rollback is not armed' >&2; exit 2;
}
[ "$(sha256sum "$archive" | awk '{print $1}')" = "$archive_sha" ] || {
    echo 'archive hash mismatch' >&2; exit 2;
}
[ "$(uci -q get wmesh.global.root_ap_enabled)" = 1 ] || {
    echo 'primary root AP must already be enabled' >&2; exit 2;
}
[ "$(uci -q get wmesh.global.root_fallback_ap_enabled 2>/dev/null || :)" != 1 ] || {
    echo 'fallback is already enabled' >&2; exit 2;
}
[ -f /tmp/run/wmeshd-root-ap/owner ] &&
    [ -d /sys/class/net/wmbh0 ] && [ -d /sys/class/net/br-lan/bridge ] || {
    echo 'primary root AP is not owned or bridge is absent' >&2; exit 2;
}
ps | grep -q '[ /]usr/libexec/wmeshd-root-ap' || {
    echo 'primary root AP supervisor is not running' >&2; exit 2;
}
ps | grep -q '[h]ostapd /tmp/run/wmeshd-root-ap/hostapd.conf' || {
    echo 'primary hostapd is not running' >&2; exit 2;
}

tmp="$save_dir/ap-payload"
mkdir -p "$tmp"
tar -xzf "$archive" -C "$tmp" ./files/etc/init.d/wmeshd-root-ap \
    ./files/usr/libexec/wmeshd-root-ap ./bin/wmeshd || exit 1
manifest=$(tar -xOzf "$archive" ./BUILD.txt | sed -n 's/^binary_sha256=//p')
[ -n "$manifest" ] && [ "$(sha256sum "$tmp/bin/wmeshd" | awk '{print $1}')" = "$manifest" ] &&
    [ "$(sha256sum /usr/sbin/wmeshd | awk '{print $1}')" = "$manifest" ] || {
    echo 'running rollout daemon does not match exact archive' >&2; exit 2;
}
for entry in 'files/etc/init.d/wmeshd-root-ap:/etc/init.d/wmeshd-root-ap' \
             'files/usr/libexec/wmeshd-root-ap:/usr/libexec/wmeshd-root-ap'; do
    source=${entry%%:*}; dest=${entry#*:}
    cp "$tmp/$source" "$dest.new.$$"
    chmod 0755 "$dest.new.$$"
done

# From this marker onward, timeout rollback restores AP payload and restarts
# the old primary supervisor. Do not clear it until the guard is committed.
: > "$save_dir/ap.restart-requested"
sync
mv -f /etc/init.d/wmeshd-root-ap.new.$$ /etc/init.d/wmeshd-root-ap
mv -f /usr/libexec/wmeshd-root-ap.new.$$ /usr/libexec/wmeshd-root-ap
uci set wmesh.global.root_fallback_ap_enabled=1
uci commit wmesh
if ! /etc/init.d/wmeshd-root-ap restart; then
    sh "$guard" rollback root "$save_dir"; exit 1
fi

i=0
while [ "$i" -lt 20 ]; do
    if [ -f /tmp/run/wmeshd-root-ap/owner ] &&
       [ -f /tmp/run/wmeshd-root-ap-wmbh1/owner ] &&
       [ -d /sys/class/net/wmbh0 ] && [ -d /sys/class/net/wmbh1 ] &&
       brctl show br-lan | grep -q wmbh0 &&
       brctl show br-lan | grep -q wmbh1 &&
       ps | grep -q '[h]ostapd /tmp/run/wmeshd-root-ap/hostapd.conf' &&
       ps | grep -q '[h]ostapd /tmp/run/wmeshd-root-ap-wmbh1/hostapd.conf'; then
        echo 'PASS exact archive AP payload active; external traffic and relay association still required'
        echo "guard_save_dir=$save_dir"
        exit 0
    fi
    sleep 1
    i=$((i + 1))
done
echo 'dual root AP did not become ready; rolling back' >&2
sh "$guard" rollback root "$save_dir"
exit 1

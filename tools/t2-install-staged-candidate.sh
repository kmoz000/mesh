#!/bin/sh
# Run on a T2 router after staging a candidate binary and arming an
# external 100 ms radio probe. Restores the prior daemon if validation fails.
set -eu

role=${ROLE:?set ROLE to root or relay}
expected=${EXPECTED_SHA256:?set the staged binary SHA-256}
candidate=${CANDIDATE:-/tmp/wmeshd-candidate5}
backup=${BACKUP:-/usr/sbin/wmeshd.pre-candidate5.gz}
new=/usr/sbin/wmeshd.new.$$
case "$role" in root|relay) ;; *) echo 'invalid role' >&2; exit 2 ;; esac
[ "$(uci -q get wmesh.global.role)" = "$role" ] || { echo 'role mismatch' >&2; exit 2; }
[ "$(sha256sum "$candidate" | awk '{print $1}')" = "$expected" ] || {
    echo 'candidate hash mismatch' >&2; exit 2;
}
"$candidate" selftest
[ -x /usr/sbin/wmeshd ] || { echo 'installed daemon missing' >&2; exit 2; }
old_sha=$(sha256sum /usr/sbin/wmeshd | awk '{print $1}')
gzip -c /usr/sbin/wmeshd >"$backup"
[ "$(gzip -dc "$backup" | sha256sum | awk '{print $1}')" = "$old_sha" ] || {
    echo 'backup hash mismatch' >&2; exit 2;
}

rollback() {
    echo 'validation failed; restoring prior daemon' >&2
    gzip -dc "$backup" >"$new"
    chmod 0755 "$new"
    mv -f "$new" /usr/sbin/wmeshd
    /etc/init.d/wmeshd restart
}

cp "$candidate" "$new"
chmod 0755 "$new"
mv -f "$new" /usr/sbin/wmeshd
if ! /etc/init.d/wmeshd restart; then rollback; exit 1; fi

i=0
while [ "$i" -lt 15 ]; do
    pid=$(pidof wmeshd 2>/dev/null || true)
    case "$pid" in ''|*' '*) sleep 1; i=$((i + 1)); continue ;; esac
    live_sha=$(sha256sum /proc/"$pid"/exe | awk '{print $1}')
    [ "$live_sha" = "$expected" ] || { sleep 1; i=$((i + 1)); continue; }
    if [ "$role" = relay ]; then
        if grep -q '"selected_path":"single"' /tmp/wmesh-status.json &&
           grep -q '"controller":{"id":"38000000000000000000000000000038","alive":true}' /tmp/wmesh-status.json &&
           [ "$(ip -o -4 addr show | grep -c '10.98.98.2/30')" -eq 1 ] &&
           ip -o -4 addr show dev wmbhsta0 | grep -q '10.98.98.2/30' &&
           ip route show default | grep -q 'dev eth0'; then
            break
        fi
    else
        if grep -q '"active_nodes":1' /tmp/wmesh-status.json &&
           brctl show br-lan | grep -q 'wmbh0' &&
           ip -o -4 addr show dev br-lan | grep -q '10.98.98.1/30'; then
            break
        fi
    fi
    sleep 1
    i=$((i + 1))
done
if [ "$i" -eq 15 ]; then rollback; exit 1; fi
printf 'PASS role=%s old_sha=%s candidate_sha=%s pid=%s uptime=%s\n' \
    "$role" "$old_sha" "$expected" "$pid" "$(awk '{print $1}' /proc/uptime)"

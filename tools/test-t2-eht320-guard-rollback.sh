#!/bin/sh
# Exercise the EHT320 trial's success and failure cleanup in an ephemeral VM.
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
docker run --rm -i -v "$root/tools/t2-eht320-guarded-trial.sh:/trial.sh:ro" busybox:1.36 sh -s <<'INNER'
set -eu
mkdir -p /etc/config /etc/init.d /tmp/sysinfo /tmp/fakebin
printf 'baseline\n' >/etc/config/wireless
printf 't2\n' >/tmp/sysinfo/board_name
cat >/tmp/wmeshd-candidate320 <<'EOF'
#!/bin/sh
[ "$1" = selftest ]
EOF
cat >/tmp/wmeshd-root-ap-320 <<'EOF'
#!/bin/sh
exit 0
EOF
cat >/etc/init.d/wmeshd-root-ap <<'EOF'
#!/bin/sh
echo "service:$1" >>/tmp/actions
EOF
cat >/tmp/fakebin/uci <<'EOF'
#!/bin/sh
case "$*" in
 '-q get wmesh.global.role') echo root;;
 '-q get wireless.wifi2.htmode') echo EHT160;;
 '-q get wireless.wifi2.channel') echo 129;;
 '-q changes wireless') :;;
 *) echo "uci:$*" >>/tmp/actions;;
esac
EOF
cat >/tmp/fakebin/ip <<'EOF'
#!/bin/sh
echo 'default via 192.168.24.1 dev eth0'
EOF
cat >/tmp/fakebin/wifi <<'EOF'
#!/bin/sh
echo "wifi:$*" >>/tmp/actions
EOF
cat >/tmp/fakebin/iw <<'EOF'
#!/bin/sh
[ "${FAKE_IW_SUCCESS:-0}" = 1 ] || exit 1
case "$*" in *' info') echo 'width: 320 MHz';; *' station get '*) echo 'associated: yes';; esac
EOF
cat >/tmp/fakebin/sleep <<'EOF'
#!/bin/sh
exit 0
EOF
chmod +x /tmp/wmeshd-candidate320 /tmp/wmeshd-root-ap-320 /etc/init.d/wmeshd-root-ap /tmp/fakebin/*
export PATH=/tmp/fakebin:$PATH
baseline=$(sha256sum /etc/config/wireless | awk '{print $1}')
if FAKE_IW_SUCCESS=0 sh /trial.sh >/tmp/failed.log 2>&1; then
 echo 'expected failed association to return nonzero' >&2; exit 1
fi
[ "$(sha256sum /etc/config/wireless | awk '{print $1}')" = "$baseline" ]
grep -q 'service:restart' /tmp/actions
grep -q 'wifi:reload_legacy wifi2' /tmp/actions
: >/tmp/actions
FAKE_IW_SUCCESS=1 sh /trial.sh >/tmp/passed.log 2>&1
[ "$(sha256sum /etc/config/wireless | awk '{print $1}')" = "$baseline" ]
grep -q 'EHT320 root AP active' /tmp/passed.log
grep -q 'service:restart' /tmp/actions
echo 'guard rollback PASS (failed association and successful trial)'
INNER

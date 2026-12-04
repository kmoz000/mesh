#!/bin/sh
# Disposable OpenWrt VM only: characterize procd stop/client ordering.
set -eu
[ "$(id -u)" = 0 ] && grep -qi openwrt /etc/os-release && command -v ubus >/dev/null || exit 1
unit=/etc/init.d/wmesh-dual-procd-fault-fixture
dir=/tmp/wmesh-dual-procd-fault-fixture
[ ! -e "$unit" ] && [ ! -e "$dir" ] && [ ! -e /etc/rc.d/S99wmesh-dual-procd-fault-fixture ] || {
	echo fixture_collision >&2; exit 1;
}
mkdir -m 0700 "$dir"
cleanup() {
	[ ! -f "$unit" ] || "$unit" stop >/dev/null 2>&1 || :
	i=0
	while [ -f "$dir/pid" ] && kill -0 "$(cat "$dir/pid")" 2>/dev/null && [ "$i" -lt 70 ]; do sleep 0.1; i=$((i+1)); done
	if [ -f "$dir/pid" ] && kill -0 "$(cat "$dir/pid")" 2>/dev/null; then
		kill -KILL "$(cat "$dir/pid")" 2>/dev/null || :
	fi
	rm -f "$unit"
	rm -rf "$dir"
}
trap cleanup EXIT HUP INT TERM
cat > "$dir/worker" <<'EOF'
#!/bin/sh
echo "$$" > /tmp/wmesh-dual-procd-fault-fixture/pid
trap 'echo received > /tmp/wmesh-dual-procd-fault-fixture/term; sleep 3; echo completed > /tmp/wmesh-dual-procd-fault-fixture/late; exit 0' TERM
while :; do sleep 1; done
EOF
cat > "$unit" <<'EOF'
#!/bin/sh /etc/rc.common
START=99
USE_PROCD=1
start_service() {
	procd_open_instance
	procd_set_param command /bin/sh /tmp/wmesh-dual-procd-fault-fixture/worker
	procd_close_instance
}
EOF
chmod 700 "$unit" "$dir/worker"
"$unit" start
i=0; while [ ! -f "$dir/pid" ] && [ "$i" -lt 50 ]; do sleep 0.1; i=$((i+1)); done
[ -f "$dir/pid" ] || { echo procd_worker_not_started >&2; exit 1; }
worker=$(cat "$dir/pid")
"$unit" stop
if kill -0 "$worker" 2>/dev/null && [ ! -f "$dir/late" ]; then
	echo procd_stop_client_returned_before_worker_exit=yes
else
	echo procd_stop_client_returned_before_worker_exit=no
fi
i=0; while [ ! -f "$dir/late" ] && kill -0 "$worker" 2>/dev/null && [ "$i" -lt 50 ]; do sleep 0.1; i=$((i+1)); done
if [ -f "$dir/late" ]; then echo procd_worker_mutated_after_stop_client=yes; else echo procd_worker_mutated_after_stop_client=no; fi

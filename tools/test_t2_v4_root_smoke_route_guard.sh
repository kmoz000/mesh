#!/bin/sh
# Pure parser test with byte-faithful captured .38 outputs; never runs on T2.
set -eu
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
fixtures=$script_dir/testdata/t2-v4-root-smoke
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT HUP INT TERM
mkdir "$work/bin"
cat > "$work/bin/cat" <<'EOF'
#!/bin/sh
case "$1" in
  /proc/sys/kernel/random/boot_id)
    printf 'test-boot\n'
    [ "${MOCK_CAT_FAIL_AFTER_OUTPUT:-0}" != 1 ] || exit 1 ;;
  /sys/class/net/br-lan/ifindex) printf '31\n' ;;
  /sys/class/net/wmbh1/ifindex) printf '42\n' ;;
  *) exit 2 ;;
esac
EOF
cat > "$work/bin/ip" <<'EOF'
#!/bin/sh
case "$*" in
  '-4 route get 10.99.99.2 from 10.99.99.1') /bin/cat "$MOCK_ROUTE" ;;
  'neigh show 10.99.99.2 dev br-lan') /bin/cat "$MOCK_NEIGH" ;;
  *) exit 2 ;;
esac
EOF
cat > "$work/bin/bridge" <<'EOF'
#!/bin/sh
[ "$*" = 'fdb show br br-lan' ] || exit 2
/bin/cat "$MOCK_FDB"
[ "${MOCK_FDB_FAIL_AFTER_OUTPUT:-0}" != 1 ] || exit 1
EOF
chmod 700 "$work/bin/cat" "$work/bin/ip" "$work/bin/bridge"
export PATH="$work/bin:/usr/bin:/bin"
export MOCK_ROUTE="$fixtures/route.txt" MOCK_NEIGH="$fixtures/neighbor.txt" MOCK_FDB="$fixtures/fdb.txt"
guard=$script_dir/t2-v4-root-smoke-route-guard.sh
"$guard" test-boot 31 42 06:03:7f:12:4b:4b > "$work/pass.txt"
grep -qx 'guard_ok boot=test-boot bridge_ifindex=31 radio_ifindex=42 peer=06:03:7f:12:4b:4b path=wmbh1' "$work/pass.txt"
reject() { if "$guard" test-boot 31 42 06:03:7f:12:4b:4b > /dev/null 2>&1; then exit 1; fi; }

printf '10.99.99.2 from 10.99.99.1 dev eth0 uid 0 \n    cache \n' > "$work/bad-route"
MOCK_ROUTE="$work/bad-route" reject
printf '10.99.99.2 from 10.99.99.1 dev br-lan uid 0 \n    cache \n    cache \n' > "$work/extra-route"
MOCK_ROUTE="$work/extra-route" reject
printf '10.99.99.2 lladdr 06:03:7f:12:4b:4b FAILED\n' > "$work/bad-neigh"
MOCK_NEIGH="$work/bad-neigh" reject
printf '06:03:7f:12:4b:4b dev eth5 master br-lan \n' > "$work/bad-fdb"
MOCK_FDB="$work/bad-fdb" reject
printf '06:03:7f:12:4b:4b dev wmbh1 master br-lan \n06:03:7f:12:4b:4b dev eth5 master br-lan \n' > "$work/duplicate-fdb"
MOCK_FDB="$work/duplicate-fdb" reject
MOCK_FDB_FAIL_AFTER_OUTPUT=1 reject
MOCK_CAT_FAIL_AFTER_OUTPUT=1 reject
echo t2_v4_route_guard_captured_parser=passed

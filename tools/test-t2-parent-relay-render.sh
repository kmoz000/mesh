#!/bin/sh
# Run on a disposable OpenWrt guest with the renderer, packaged init and real
# cameshd as arguments. All fixture paths and UCI operations stay in /tmp.
set -eu
umask 077
renderer=$1; init=$2; bin=$3
d=$(mktemp -d /tmp/relay-render-test.XXXXXX)
trap 'rm -rf "$d"' EXIT
mkdir "$d/mock" "$d/stage"
cp "$init" "$d/stage/init"
export RENDER_TEST_BIN="$bin" RENDER_TEST_DIR="$d"
cat >"$d/stage/cameshd" <<'BIN'
#!/bin/sh
case "$1/$2" in
parent-capable/source)
    [ "$3" = -station-if ] && [ "$4" = sta-test ] &&
    [ "$5" = -root-ip ] && [ "$6" = 198.18.23.41 ] || exit 1
    echo 198.18.23.42;;
parent-capable/relay) exec "$RENDER_TEST_BIN" "$@";;
*) exit 1;;
esac
BIN
cat >"$d/mock/ubus" <<'UBUS'
#!/bin/sh
[ "$1/$2/$3" = call/service/list ] || exit 1
cat "$RENDER_TEST_DIR/procd"
UBUS
chmod 700 "$d/mock/ubus" "$d/stage/cameshd"
# The generic OpenWrt image omits stat. QSDK provides it. Check the actual
# stage ownership and mode with numeric ls in that one fixture call.
if ! command -v stat >/dev/null; then
    cat >"$d/mock/stat" <<'STAT'
#!/bin/sh
[ "$1" = -c ] && [ "$2" = '%u:%a' ] && [ "$3" = "$RENDER_TEST_DIR/stage" ] || exit 1
ls -ldn "$3" | awk '$1=="drwx------" && $3==0{print "0:700"; ok=1} END{exit !ok}'
STAT
    chmod 700 "$d/mock/stat"
fi
PATH="$d/mock:$PATH"
cat >"$d/wmesh" <<CFG
config wmesh 'global'
    option enabled '1'
    option role 'relay'
    option net '574d534801020304'
    option id 'b0000000000000000000000000000003'
    option controller_id 'c0000000000000000000000000000001'
    option key_file '$d/control.key'
    option backhaul_key_file '$d/bh.key'
    option backhaul_ssid 'test-backhaul'
    option backhaul_radio 'test-phy'
    option backhaul_sta_if 'sta-test'
    option backhaul_mlo_ssid 'test-mlo'
    option backhaul_mlo_radios 'test-phy other-phy'
CFG
echo test >"$d/bh.key"; echo test >"$d/control.key"
cat >"$d/procd" <<JSON
{"wmeshd":{"instances":{"instance1":{"running":true,"command":["/usr/sbin/wmeshd","agent","-net","574d534801020304","-controller-id","c0000000000000000000000000000001","-key-file","$d/control.key","-key-id","1","-status","/tmp/wmesh-status.json","-id","b0000000000000000000000000000003"],"env":{"WMESH_AP_MODE":"relay","WMESH_BACKHAUL_SSID":"test-backhaul","WMESH_BACKHAUL_RADIO":"test-phy","WMESH_BACKHAUL_STA_IF":"sta-test","WMESH_BACKHAUL_KEY_FILE":"$d/bh.key","WMESH_BACKHAUL_MLO_SSID":"test-mlo","WMESH_BACKHAUL_MLO_RADIOS":"test-phy other-phy"}}}}}
JSON
# Substitute only the fixture's UCI location. The real guest UCI, jshn,
# packaged init and candidate relay preflight perform the rest.
sed -e "s@/etc/config/wmesh@$d/wmesh@g" -e "s@uci changes wmesh@uci -c $d -P $d changes wmesh@g" "$renderer" >"$d/render"
run() { sh "$d/render" "$d/stage" relay sta-test 198.18.23.41 "$1"; }
run 198.18.23.42 >"$d/receipt"
grep -x 'station_ownership=runtime_check_required' "$d/receipt"
grep -x 'future_command_verified=true' "$d/receipt"
grep -x 'future_environment_verified=true' "$d/receipt"
if run 198.18.23.43; then exit 1; fi
sed -i 's/"test-mlo"/"wrong-mlo"/' "$d/procd"
if run 198.18.23.42; then exit 1; fi
echo relay_render_fixture_passed

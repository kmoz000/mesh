#!/bin/sh
# Disposable QEMU/OpenWrt only: exercise the bounded 60 s logger with mocked network tools.
set -eu
guard_fail() { echo "logger_vm_guard=$1" >&2; exit 2; }
sentinel=/tmp/wmesh-disposable-vm-authorized
[ -f "$sentinel" ] && [ ! -L "$sentinel" ] &&
 [ "$(stat -c '%u:%a' "$sentinel")" = 0:600 ] &&
 [ "$(cat "$sentinel")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] || guard_fail sentinel
{ cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null |
  tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; } || guard_fail model
ls /sys/bus/virtio/devices/virtio* >/dev/null 2>&1 || guard_fail virtio
for device in wmbhsta0 wmbhsta1 eth5; do [ ! -e "/sys/class/net/$device" ] || guard_fail t2_interface; done
if lsmod | grep -Eq '^(wifi_3_0|qca_ol)[[:space:]]'; then guard_fail t2_module; fi
logger=${1:?pass staged logger source}
[ -f "$logger" ] && [ ! -L "$logger" ] && [ "$(stat -c '%u:%a' "$logger")" = 0:700 ] || guard_fail logger_file_mode
boot=$(cat /proc/sys/kernel/random/boot_id)
sha=$(sha256sum "$logger" | awk '{print $1}')
state=/tmp/wmesh-icmp-route-v2-vm-test
[ ! -e "$state" ] || guard_fail state_collision
mock=/tmp/wmesh-icmp-route-v2-vm-mock
mkdir -m 700 "$mock"
trap 'rm -rf "$mock" "$state"' EXIT
cat > "$mock/ip" <<'MOCK'
#!/bin/sh
[ "$*" = '-4 route get 10.98.98.1' ] || exit 2
echo '10.98.98.1 via 10.98.99.1 dev wmbhsta0 src 10.98.99.2'
MOCK
cat > "$mock/ping" <<'MOCK'
#!/bin/sh
[ "$1" = '-I' ] && [ "$2" = wmbhsta0 ] || exit 2
echo '64 bytes from 10.98.98.1: seq=0 ttl=64 time=1.0 ms'
MOCK
cat > "$mock/usleep" <<'MOCK'
#!/bin/sh
[ "$*" = 200000 ] || exit 2
sleep 0.2
MOCK
chmod 700 "$mock/ip" "$mock/ping" "$mock/usleep"
sleep 0.2 || guard_fail fractional_sleep
set +e
PATH="$mock:/usr/sbin:/usr/bin:/sbin:/bin" sh "$logger" "$boot" "$sha" 61 "$state" > "$mock/rejected.out" 2>&1
rejected=$?
set -e
[ "$rejected" -ne 0 ] && grep -q 'duration_out_of_range' "$mock/rejected.out" && [ ! -e "$state" ] || exit 1
echo logger_v2_rejects_61_seconds=passed
before=$(awk '{print int($1)}' /proc/uptime)
if ! PATH="$mock:/usr/sbin:/usr/bin:/sbin:/bin" sh "$logger" "$boot" "$sha" 60 "$state" > "$mock/stdout" 2> "$mock/stderr"; then
    cat "$mock/stderr" >&2
    guard_fail logger_run
fi
after=$(awk '{print int($1)}' /proc/uptime)
elapsed=$((after - before))
csv_lines=$(wc -l < "$state/samples.csv")
printf 'logger_vm_elapsed_s=%s csv_lines=%s\n' "$elapsed" "$csv_lines"
cat "$mock/stderr"
[ "$elapsed" -ge 59 ] && [ "$elapsed" -le 63 ] || exit 1
grep -q "^ready=1 destination=10.98.98.1 boot=$boot duration_s=60 .*csv=$state/samples.csv$" "$mock/stderr" || exit 1
grep -q "^icmp_route_summary samples=[0-9][0-9]* replies=[0-9][0-9]* losses=0 boot=$boot csv=$state/samples.csv$" "$mock/stderr" || exit 1
summary=$(grep '^icmp_route_summary ' "$mock/stderr")
set -- $summary
samples=${2#samples=}
replies=${3#replies=}
losses=${4#losses=}
# QEMU measured 94 samples/60s; require at least 1/s with slack, never >5/s.
[ "$samples" -eq "$((csv_lines - 1))" ] && [ "$samples" -ge 60 ] &&
 [ "$samples" -le 300 ] && [ "$replies" -gt 0 ] && [ "$losses" -eq 0 ] || exit 1
echo logger_v2_60_seconds_bounded_mocked=passed

#!/usr/bin/env bash
# Disposable OpenWrt 24.10.4 arm64 procd fault test on a hosted Linux runner.
set -Eeuo pipefail

repo_root=$(cd "$(dirname "$0")/.." && pwd)
vm_dir=$(mktemp -d)
vm_pidfile=$vm_dir/qemu.pid
cleanup() {
  if [[ -s $vm_pidfile ]]; then
    vm_pid=$(cat "$vm_pidfile")
    kill "$vm_pid" 2>/dev/null || true
    wait "$vm_pid" 2>/dev/null || true
  fi
  [[ ! -f $vm_dir/serial.log ]] || cp "$vm_dir/serial.log" "$repo_root/vm-serial.log"
  rm -rf "$vm_dir"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

release=24.10.4
base="https://downloads.openwrt.org/releases/$release/targets/armsr/armv8"
kernel="openwrt-$release-armsr-armv8-generic-kernel.bin"
rootfs="openwrt-$release-armsr-armv8-generic-ext4-rootfs.img.gz"
curl --fail --silent --show-error --location --retry 3 "$base/sha256sums" -o "$vm_dir/sha256sums"
for name in "$kernel" "$rootfs"; do
  expected=$(awk -v name="$name" '$2 == name || $2 == "*" name {print $1}' "$vm_dir/sha256sums")
  [[ $expected =~ ^[0-9a-f]{64}$ ]] || { echo "missing_official_checksum=$name" >&2; exit 1; }
  curl --fail --silent --show-error --location --retry 3 "$base/$name" -o "$vm_dir/$name"
  actual=$(sha256sum "$vm_dir/$name" | awk '{print $1}')
  [[ $actual == "$expected" ]] || { echo "checksum_mismatch=$name" >&2; exit 1; }
done

gzip -dc "$vm_dir/$rootfs" > "$vm_dir/disk.img"
qemu-img resize -f raw "$vm_dir/disk.img" 768M >/dev/null
qemu-system-aarch64 \
  -M virt,accel=tcg -cpu cortex-a72 -smp 2 -m 1024 -display none \
  -kernel "$vm_dir/$kernel" -append 'root=/dev/vda rootwait console=ttyAMA0' \
  -drive "file=$vm_dir/disk.img,format=raw,if=virtio" \
  -netdev 'user,id=n0,net=192.168.1.0/24,host=192.168.1.2,dns=192.168.1.3,hostfwd=tcp:127.0.0.1:2222-192.168.1.1:22' \
  -device virtio-net-pci,netdev=n0 -serial "file:$vm_dir/serial.log" \
  -daemonize -pidfile "$vm_pidfile"

ssh_opts=(-p 2222 -o BatchMode=yes -o ConnectTimeout=3 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR)
ready=0
for _ in $(seq 1 180); do
  if ssh "${ssh_opts[@]}" root@127.0.0.1 true >/dev/null 2>&1; then ready=1; break; fi
  sleep 2
done
[[ $ready == 1 ]] || { echo 'openwrt_ssh_not_ready' >&2; tail -n 80 "$vm_dir/serial.log" >&2; exit 1; }
ssh "${ssh_opts[@]}" root@127.0.0.1 \
  'command -v ubus; command -v jsonfilter; command -v flock; command -v hexdump; command -v sha256sum' \
  | tee "$repo_root/vm-prerequisites.log"
# Match the existing local vlab setup: stock BusyBox sleep in this image
# rejects the 0.1-second polling interval used by the fault fixtures.
ssh "${ssh_opts[@]}" root@127.0.0.1 \
  'ip route replace default via 192.168.1.2; mkdir -p /tmp/resolv.conf.d; echo "nameserver 192.168.1.3" > /tmp/resolv.conf.d/resolv.conf.auto; opkg update >/tmp/wmesh-ci-opkg-update.log 2>&1 || { tail -n 12 /tmp/wmesh-ci-opkg-update.log; exit 1; }; opkg install coreutils-sleep >/tmp/wmesh-ci-opkg-install.log 2>&1 || { tail -n 12 /tmp/wmesh-ci-opkg-install.log; exit 1; }; sleep 0.1; command -v sleep' \
  | tee -a "$repo_root/vm-prerequisites.log"

scp_opts=(-O -q -P 2222 -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR)
scp "${scp_opts[@]}" \
  "$repo_root/tools/t2-relay39-dual-route-sameboot-rescue.sh" \
  "$repo_root/tools/t2-relay39-dual-route-boot-rescue.sh" \
  "$repo_root/tools/test_t2_relay39_dual_sameboot.sh" \
  "$repo_root/tools/test_t2_relay39_dual_procd_vm.sh" \
  root@127.0.0.1:/tmp/
timeout 600 ssh "${ssh_opts[@]}" root@127.0.0.1 \
  'sh /tmp/test_t2_relay39_dual_procd_vm.sh && sh /tmp/test_t2_relay39_dual_sameboot.sh /tmp/t2-relay39-dual-route-sameboot-rescue.sh /tmp/t2-relay39-dual-route-boot-rescue.sh' \
  2>&1 | tee "$repo_root/vm-test.log"

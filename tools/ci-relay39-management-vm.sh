#!/usr/bin/env bash
# Disposable OpenWrt 24.10.4 arm64 VM, scoped to hosted CI branch only.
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
kernel_sha=5175c026ad2fb75ef7db7e6b61889e9304ad444081bb972831f451cc58f974b2
rootfs_sha=d448813d12bc9b6bb54bcc6fb599dd1aa73ac55fa446163d65100bed8b8bf8ab
for item in "$kernel:$kernel_sha" "$rootfs:$rootfs_sha"; do
  name=${item%%:*}; expected=${item#*:}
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
[[ $ready == 1 ]] || { echo openwrt_ssh_not_ready >&2; tail -n 80 "$vm_dir/serial.log" >&2; exit 1; }
ssh "${ssh_opts[@]}" root@127.0.0.1 \
  'cat /etc/openwrt_release | grep DESCRIPTION; command -v sha256sum; command -v ip; command -v uci' \
  | tee "$repo_root/vm-prerequisites.log"
ssh "${ssh_opts[@]}" root@127.0.0.1 \
  'ip route replace default via 192.168.1.2; mkdir -p /tmp/resolv.conf.d; echo "nameserver 192.168.1.3" > /tmp/resolv.conf.d/resolv.conf.auto; opkg update >/tmp/wmesh-ci-opkg-update.log 2>&1 || { tail -n 12 /tmp/wmesh-ci-opkg-update.log; exit 1; }; opkg install coreutils-nohup flock >/tmp/wmesh-ci-opkg-install.log 2>&1 || { tail -n 12 /tmp/wmesh-ci-opkg-install.log; exit 1; }; test -x /usr/bin/nohup; test -x /usr/bin/flock; command -v nohup; command -v flock; opkg list-installed | grep -E "^(coreutils-nohup|flock) "' \
  | tee -a "$repo_root/vm-prerequisites.log"

actor="$repo_root/tools/t2-relay39-5g-management-trial.sh"
fixture="$repo_root/tools/test_t2_relay39_5g_management_trial_vm.sh"
scp_opts=(-O -q -P 2222 -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR)
scp "${scp_opts[@]}" "$actor" "$fixture" root@127.0.0.1:/tmp/
for name in "${actor##*/}" "${fixture##*/}"; do
  local_sha=$(sha256sum "$repo_root/tools/$name" | awk '{print $1}')
  guest_sha=$(ssh "${ssh_opts[@]}" root@127.0.0.1 "sha256sum /tmp/$name" | awk '{print $1}')
  [[ $guest_sha == "$local_sha" ]] || { echo "staged_hash_mismatch=$name" >&2; exit 1; }
done
timeout 1200 ssh "${ssh_opts[@]}" root@127.0.0.1 \
  'touch /tmp/management-trial-vm-authorized; trap "rm -f /tmp/management-trial-vm-authorized" EXIT; sh /tmp/test_t2_relay39_5g_management_trial_vm.sh /tmp/t2-relay39-5g-management-trial.sh' \
  2>&1 | tee "$repo_root/vm-test.log"

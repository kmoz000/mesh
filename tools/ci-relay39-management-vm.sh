#!/usr/bin/env bash
# Disposable OpenWrt 24.10.4 arm64 VM, scoped to hosted CI branch only.
set -Eeuo pipefail

repo_root=$(cd "$(dirname "$0")/.." && pwd)
vm_dir=$(mktemp -d)
vm_pidfile=$vm_dir/qemu.pid
vm_start_ticks=
same_vm() {
  local pid=$1 current state
  [[ -n $vm_start_ticks && -r /proc/$pid/stat ]] || return 1
  current=$(awk '{print $22}' "/proc/$pid/stat" 2>/dev/null) || return 1
  state=$(awk '{print $3}' "/proc/$pid/stat" 2>/dev/null) || return 1
  [[ $current == "$vm_start_ticks" && $state != Z && $state != X ]]
}
cleanup() {
  if [[ -s $vm_pidfile ]]; then
    vm_pid=$(cat "$vm_pidfile")
    # The QEMU PID belongs to this fresh directory only. Give the guest a
    # bounded orderly shutdown, then drain the exact original host process.
    if same_vm "$vm_pid"; then
      timeout --signal=TERM --kill-after=3s 8s ssh -p 2222 \
        -o BatchMode=yes -o ConnectTimeout=3 -o StrictHostKeyChecking=no \
        -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR \
        root@127.0.0.1 poweroff >/dev/null 2>&1 || true
      for _ in $(seq 1 5); do same_vm "$vm_pid" || break; sleep 1; done
      if same_vm "$vm_pid"; then kill -TERM "$vm_pid" 2>/dev/null || true; fi
      for _ in $(seq 1 5); do same_vm "$vm_pid" || break; sleep 1; done
      if same_vm "$vm_pid"; then kill -KILL "$vm_pid" 2>/dev/null || true; fi
    fi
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
vm_pid=$(cat "$vm_pidfile")
vm_start_ticks=$(awk '{print $22}' "/proc/$vm_pid/stat")
[[ $vm_start_ticks =~ ^[0-9]+$ ]] || { echo qemu_identity_unreadable >&2; exit 1; }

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
  'ip route replace default via 192.168.1.2; mkdir -p /tmp/resolv.conf.d; echo "nameserver 192.168.1.3" > /tmp/resolv.conf.d/resolv.conf.auto; opkg update >/tmp/wmesh-ci-opkg-update.log 2>&1 || { tail -n 12 /tmp/wmesh-ci-opkg-update.log; exit 1; }; opkg install coreutils-nohup flock coreutils-stat >/tmp/wmesh-ci-opkg-install.log 2>&1 || { tail -n 12 /tmp/wmesh-ci-opkg-install.log; exit 1; }; test -x /usr/bin/nohup; test -x /usr/bin/flock; command -v nohup; command -v flock; command -v stat; test "$(stat -c "%u:%a" /tmp/run)" = 0:755; opkg list-installed | grep -E "^(coreutils-nohup|flock|coreutils-stat) "' \
  | tee -a "$repo_root/vm-prerequisites.log"

sources=(
  t2-relay39-5g-management-trial.sh
  t2-relay39-5g-management-boot-rescue.sh
  t2-relay39-5g-management-rescue.init
  t2-relay39-5g-management-guard.sh
  t2-relay39-5g-persistent-assoc.sh
  test_t2_relay39_5g_management_trial_vm.sh
)
expected=(
  2b705cf2716133ee3546e1b1c5494d681ebae8e9ca527d49784fadd708f04797
  96714349410851dd65da607d87a95f609a3cd94676f7012d80649d3861f2ff40
  a25402d18e776b5fd9f58dfba2e00ea68e8f85caa47009d6d4e64fb462952371
  3f8d390343b0a0acb623c73d4a739732fc1dbaa209db990a3b40b32582822648
  6fe61ba305917ab1fe9046eaedf2311caf9b8d4d894ee45fed1c97986916cfbd
  c6f020f379038baff474bc55830ba7eb4e2b9da60daaf44a93170aef43639d39
)
for i in "${!sources[@]}"; do
  local_sha=$(sha256sum "$repo_root/tools/${sources[$i]}" | awk '{print $1}')
  [[ $local_sha == "${expected[$i]}" ]] || { echo "source_hash_mismatch=${sources[$i]}" >&2; exit 1; }
done
scp_opts=(-O -q -P 2222 -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR)
stage_paths=()
for name in "${sources[@]}"; do stage_paths+=("$repo_root/tools/$name"); done
scp "${scp_opts[@]}" "${stage_paths[@]}" root@127.0.0.1:/tmp/
for name in "${sources[@]}"; do
  local_sha=$(sha256sum "$repo_root/tools/$name" | awk '{print $1}')
  guest_sha=$(ssh "${ssh_opts[@]}" root@127.0.0.1 "sha256sum /tmp/$name" | awk '{print $1}')
  [[ $guest_sha == "$local_sha" ]] || { echo "staged_hash_mismatch=$name" >&2; exit 1; }
done
set +e
timeout --signal=TERM --kill-after=10s 1200s ssh "${ssh_opts[@]}" root@127.0.0.1 \
  'touch /tmp/management-trial-vm-authorized; trap "rm -f /tmp/management-trial-vm-authorized" EXIT; sh /tmp/test_t2_relay39_5g_management_trial_vm.sh /tmp/t2-relay39-5g-management-trial.sh /tmp/t2-relay39-5g-management-boot-rescue.sh /tmp/t2-relay39-5g-management-guard.sh /tmp/t2-relay39-5g-management-rescue.init' \
  2>&1 | tee "$repo_root/vm-test.log"
suite_rc=${PIPESTATUS[0]}
set -e
if (( suite_rc != 0 )); then
  echo "suite_rc=$suite_rc" >> "$repo_root/vm-test.log"
  timeout --signal=TERM --kill-after=3s 8s ssh "${ssh_opts[@]}" root@127.0.0.1 \
    'for name in arm.inprogress watch.ready watch.log start.intent start.owner cleanup.intent stop.request quarantined; do file=/tmp/run/wmesh-relay39-5g-management-trial/$name; if [ -f "$file" ]; then echo "present=$name"; case "$name" in watch.log) tail -n 12 "$file";; esac; fi; done; ubus call service list '\''{"name":"wmesh-relay39-management-rescue"}'\'' 2>/dev/null | head -c 1000' \
    > "$repo_root/vm-diagnostics.log" 2>&1 || echo diagnostic_unavailable >> "$repo_root/vm-diagnostics.log"
  exit "$suite_rc"
fi

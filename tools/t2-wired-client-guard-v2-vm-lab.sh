#!/bin/sh
# Exercise the wired/client rollback guard inside the disposable OpenWrt VM.
# Requires tools/vlab/vlab.py setup and SSH on 127.0.0.1:2222.
set -eu
cd "$(dirname "$0")/.."
archive=${1:?candidate21 ARM64 archive required}
out=${2:-build/t2-wired-client-guard-v2-vm.txt}
[ -f "$archive" ] || { echo 'archive missing' >&2; exit 2; }
mkdir -p "$(dirname "$out")"
ssh_opts='-p 2222 -o LogLevel=ERROR -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=5 -o BatchMode=yes'
scp_opts='-O -P 2222 -o LogLevel=ERROR -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=5 -o BatchMode=yes'
ssh $ssh_opts root@127.0.0.1 'test ! -e /root/wmeshd-wired-client-v2-vm/backup'
scp $scp_opts tools/t2-wired-client-guard-v2.sh tools/t2-wired-client-boot-v2.sh \
    tools/t2-wired-client-guard-v2-vm-inner.sh root@127.0.0.1:/root/
scp $scp_opts "$archive" root@127.0.0.1:/tmp/wired-v2-c21.tar.gz
ssh $ssh_opts root@127.0.0.1 '
    mkdir -p /root/wmeshd-wired-client-v2-vm
    cp /root/t2-wired-client-guard-v2.sh /root/wmeshd-wired-client-v2-vm/guard.sh
    cp /root/t2-wired-client-boot-v2.sh /root/wmeshd-wired-client-v2-vm/boot.sh
    tar -xOzf /tmp/wired-v2-c21.tar.gz ./bin/wmeshd > /root/wmeshd-wired-client-v2-vm/candidate21
    chmod 0755 /root/wmeshd-wired-client-v2-vm/candidate21
'
tmp="$out.tmp.$$"
case "${WMESH_VM_SKIP_TIMER:-0}" in 0|1) ;; *) echo 'invalid WMESH_VM_SKIP_TIMER' >&2; exit 2;; esac
if ssh $ssh_opts root@127.0.0.1 "WMESH_VM_SKIP_TIMER=${WMESH_VM_SKIP_TIMER:-0} sh /root/t2-wired-client-guard-v2-vm-inner.sh run" > "$tmp" 2>&1; then
    mv "$tmp" "$out"
    cat "$out"
else
    rc=$?
    cat "$tmp" >&2
    rm -f "$tmp"
    exit "$rc"
fi

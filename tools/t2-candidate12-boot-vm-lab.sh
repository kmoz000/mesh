#!/bin/sh
# Reboot the disposable OpenWrt VM with candidate12 boot rollback armed.
set -eu
cd "$(dirname "$0")/.."
out=${1:-build/t2-candidate12-boot-vm.txt}
mode=${2:-rollback}
case "$mode" in rollback|commit) ;; *) echo 'mode must be rollback or commit' >&2; exit 2 ;; esac
mkdir -p "$(dirname "$out")"
ssh_opts='-p 2222 -o LogLevel=ERROR -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=5 -o BatchMode=yes'
lab=/tmp/wmeshd-candidate12-rollback-vm
ssh $ssh_opts root@127.0.0.1 "test ! -e $lab && mkdir -p $lab"
scp -O -P 2222 -o LogLevel=ERROR -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
    tools/t2-candidate12-rollback-guard.sh tools/t2-candidate12-boot-guard.sh \
    tools/t2-install-staged-candidate12.sh tools/t2-candidate12-rollback-vm-inner.sh \
    root@127.0.0.1:$lab/
ssh $ssh_opts root@127.0.0.1 "mv $lab/t2-candidate12-rollback-guard.sh $lab/guard.sh; mv $lab/t2-candidate12-boot-guard.sh $lab/boot.sh; mv $lab/t2-install-staged-candidate12.sh $lab/wrapper.sh; mv $lab/t2-candidate12-rollback-vm-inner.sh $lab/inner.sh"
tmp_out="$out.tmp.$$"
fixture_ready=0
cleanup() {
    if [ "$fixture_ready" = 1 ]; then
        ssh $ssh_opts root@127.0.0.1 'sh /root/wmeshd-candidate12-vm-inner.sh cleanup' >/dev/null 2>&1 || :
    fi
    rm -f "$tmp_out"
}
trap cleanup EXIT HUP INT TERM
ssh $ssh_opts root@127.0.0.1 "sh $lab/inner.sh setup" > "$tmp_out"
fixture_ready=1
if [ "$mode" = rollback ]; then
    if ssh $ssh_opts root@127.0.0.1 "sh $lab/inner.sh launch_boot" >> "$tmp_out" 2>&1; then
        echo 'FAIL initiating shell unexpectedly survived' >> "$tmp_out"
        exit 1
    fi
else
    ssh $ssh_opts root@127.0.0.1 "sh $lab/inner.sh launch_commit" >> "$tmp_out" 2>&1
fi
if [ "$mode" = rollback ]; then
    ssh $ssh_opts root@127.0.0.1 'test -f /etc/wmeshd-candidate12-rollback.active && test -L /etc/rc.d/S15wmeshd-candidate12-rollback && test -f /root/wmeshd-candidate12-vmtest/guard.ready'
    echo 'PASS persistent boot hook armed before reboot' >> "$tmp_out"
else
    ssh $ssh_opts root@127.0.0.1 'test -f /root/wmeshd-candidate12-vmtest/committed && test ! -e /etc/wmeshd-candidate12-rollback.active && test ! -e /etc/rc.d/S15wmeshd-candidate12-rollback'
    echo 'PASS explicit commit disarmed persistent boot hook before reboot' >> "$tmp_out"
fi
old_boot=$(ssh $ssh_opts root@127.0.0.1 'cat /proc/sys/kernel/random/boot_id')
ssh $ssh_opts root@127.0.0.1 reboot >/dev/null 2>&1 || :
i=0
while :; do
    if [ "$mode" = rollback ]; then
        ssh $ssh_opts root@127.0.0.1 'test -f /root/wmeshd-candidate12-vmtest/boot-restored' 2>/dev/null && break
    else
        new_boot=$(ssh $ssh_opts root@127.0.0.1 'cat /proc/sys/kernel/random/boot_id' 2>/dev/null || :)
        [ -z "$new_boot" ] || [ "$new_boot" = "$old_boot" ] || break
    fi
    i=$((i + 1))
    [ "$i" -lt 90 ] || { cat "$tmp_out" >&2; echo 'boot rollback deadline exceeded' >&2; exit 1; }
    sleep 1
done
if [ "$mode" = rollback ]; then
    ssh $ssh_opts root@127.0.0.1 'sh /root/wmeshd-candidate12-vm-inner.sh verify_boot' >> "$tmp_out"
else
    ssh $ssh_opts root@127.0.0.1 'sh /root/wmeshd-candidate12-vm-inner.sh verify_commit' >> "$tmp_out"
fi
ssh $ssh_opts root@127.0.0.1 'sh /root/wmeshd-candidate12-vm-inner.sh cleanup' >> "$tmp_out"
fixture_ready=0
mv "$tmp_out" "$out"
trap - EXIT HUP INT TERM
cat "$out"

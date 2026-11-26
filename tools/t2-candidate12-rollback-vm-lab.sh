#!/bin/sh
# Run the killed-SSH-shell rollback trial in the already-running disposable VM.
set -eu
cd "$(dirname "$0")/.."
out=${1:-build/t2-candidate12-rollback-vm.txt}
mkdir -p "$(dirname "$out")"
ssh_opts='-p 2222 -o LogLevel=ERROR -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=5 -o BatchMode=yes'
ssh $ssh_opts root@127.0.0.1 'test ! -e /tmp/wmeshd-candidate12-rollback-vm && mkdir -p /tmp/wmeshd-candidate12-rollback-vm'
scp -O -P 2222 -o LogLevel=ERROR -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
    tools/t2-candidate12-rollback-guard.sh tools/t2-candidate12-boot-guard.sh tools/t2-install-staged-candidate12.sh tools/t2-candidate12-rollback-vm-inner.sh \
    root@127.0.0.1:/tmp/wmeshd-candidate12-rollback-vm/
ssh $ssh_opts root@127.0.0.1 'mv /tmp/wmeshd-candidate12-rollback-vm/t2-candidate12-rollback-guard.sh /tmp/wmeshd-candidate12-rollback-vm/guard.sh; mv /tmp/wmeshd-candidate12-rollback-vm/t2-candidate12-boot-guard.sh /tmp/wmeshd-candidate12-rollback-vm/boot.sh; mv /tmp/wmeshd-candidate12-rollback-vm/t2-install-staged-candidate12.sh /tmp/wmeshd-candidate12-rollback-vm/wrapper.sh; mv /tmp/wmeshd-candidate12-rollback-vm/t2-candidate12-rollback-vm-inner.sh /tmp/wmeshd-candidate12-rollback-vm/inner.sh'
tmp_out="$out.tmp.$$"
fixture_ready=0
cleanup() {
    if [ "$fixture_ready" = 1 ]; then
        ssh $ssh_opts root@127.0.0.1 'sh /tmp/wmeshd-candidate12-rollback-vm/inner.sh cleanup' >/dev/null 2>&1 || :
    fi
    rm -f "$tmp_out"
}
trap cleanup EXIT HUP INT TERM
ssh $ssh_opts root@127.0.0.1 'sh /tmp/wmeshd-candidate12-rollback-vm/inner.sh setup' > "$tmp_out"
fixture_ready=1
if ssh $ssh_opts root@127.0.0.1 'sh /tmp/wmeshd-candidate12-rollback-vm/inner.sh launch' >> "$tmp_out" 2>&1; then
    echo 'FAIL initiating shell unexpectedly survived' >> "$tmp_out"
    cat "$tmp_out" >&2
    exit 1
fi
i=0
until ssh $ssh_opts root@127.0.0.1 'test -f /root/wmeshd-candidate12-vmtest/rolled-back' 2>/dev/null; do
    i=$((i + 1))
    [ "$i" -lt 40 ] || { cat "$tmp_out" >&2; echo 'guard deadline exceeded' >&2; exit 1; }
    sleep 1
done
ssh $ssh_opts root@127.0.0.1 'sh /tmp/wmeshd-candidate12-rollback-vm/inner.sh verify' >> "$tmp_out"
ssh $ssh_opts root@127.0.0.1 'sh /tmp/wmeshd-candidate12-rollback-vm/inner.sh cleanup' >> "$tmp_out"
fixture_ready=0
mv "$tmp_out" "$out"
trap - EXIT HUP INT TERM
cat "$out"

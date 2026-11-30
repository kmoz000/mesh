"""Exercise the physical bundle copy/validation on a disposable OpenWrt clone."""
import argparse
import json
from pathlib import Path
import subprocess
import tempfile
import bundle

p=argparse.ArgumentParser();p.add_argument("guest",type=Path);args=p.parse_args()
g=args.guest.resolve()
def guest(n,cmd,data=None):
    return subprocess.run([str(g/"ssh"),"set -eu; "+cmd],input=data,stdout=subprocess.PIPE,check=True).stdout.decode()
# Exercise the same invariant over simulated device identity and real tmpfs.
bundle.remote=guest
bundle.identity=lambda n:guest(n,"cat /proc/sys/kernel/random/boot_id /sys/class/net/lo/ifindex")
guest("39","test ! -e /tmp/ca-service-wired-39")
with tempfile.TemporaryDirectory() as state:
    entry=bundle.create("39",(g/"cameshd").read_bytes(),(g/"stream").read_bytes(),Path(state))
    def copy_fails(e):
        try:
            bundle.materialize("39",e)
        except (RuntimeError,subprocess.CalledProcessError):return
        raise AssertionError("unexpected cache reuse")
    try:
        for i in range(10):
            bundle.materialize("39",entry)
            guest("39",'cd /tmp/ca-service-wired-39; sha256sum -c SHA256SUMS >/dev/null; test ! -e last-fault; touch last-fault; rm guard cameshd stream SHA256SUMS last-fault; cd /; rmdir /tmp/ca-service-wired-39')
        print("clean verified cache materializations = 10")
        altered=dict(entry,identity="changed")
        copy_fails(altered)
        print("different device identity refused")
        guest("39","mkdir /tmp/ca-service-wired-39; touch /tmp/ca-service-wired-39/foreign")
        copy_fails(entry)
        guest("39","test -e /tmp/ca-service-wired-39/foreign; rm /tmp/ca-service-wired-39/foreign; rmdir /tmp/ca-service-wired-39")
        print("existing trial state preserved")
        cache=bundle.cache_path(entry)
        guest("39",f"chmod 700 {cache}/stream; printf x >> {cache}/stream; chmod 500 {cache}/stream")
        copy_fails(entry)
        guest("39","test ! -e /tmp/ca-service-wired-39")
        print("changed binary digest refused without creating trial state")
    finally:
        bundle.remove("39",entry)
        guest("39","test ! -e "+bundle.cache_path(entry))
        print("guest artifact cache removed")

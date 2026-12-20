"""Manage the one scoped, router-timed Wi-Fi SSH exception for this campaign."""
import argparse
import json
from pathlib import Path
import re
import bundle

TAG="carrier10"
RULE_SHA="ffbbd775fd3c99c8c61c5d2b4b6b89be450d49b001b7880c9736c8cd6ebf87ef"
ARMED="/tmp/wmesh-backhaul-ssh-"+TAG

def prefix(receipt):
    stage=receipt["stage"]
    if not re.fullmatch(r"/tmp/ca-ten-wifi\.[A-Za-z0-9]{6}",stage):
        raise ValueError("invalid Wi-Fi lease stage")
    if not re.fullmatch(r"[a-f0-9-]{36}",receipt["boot"]):
        raise ValueError("invalid lease boot")
    return (f'd={stage}; state={ARMED}; test "$(cat /proc/sys/kernel/random/boot_id)" = {receipt["boot"]}; '
            f'test ! -L "$d"; test ! -L "$d/guard"; test "$(sha256sum "$d/guard" | cut -d\' \' -f1)" = {RULE_SHA}; ')

def check(receipt,minimum=110):
    cmd=prefix(receipt)
    cmd+=f'sh "$d/guard" status {TAG}; now=$(cut -d. -f1 /proc/uptime); remain=$(({int(receipt["due"])}-now)); test "$remain" -ge {minimum}; echo "remaining_seconds=$remain"'
    return bundle.remote("39",cmd)

def main():
    p=argparse.ArgumentParser();p.add_argument("op",choices=["arm","status","stop"]);p.add_argument("receipt",type=Path)
    a=p.parse_args()
    if a.op=="arm":
        data=(bundle.TOOLS.parent/"t2-temporary-relay-backhaul-ssh.sh").read_bytes()
        if bundle.sha(data)!=RULE_SHA or a.receipt.exists():raise SystemExit("guard digest or receipt conflict")
        cmd=f'''umask 077; set -- $SSH_CONNECTION; test "$1,$3" = 192.168.24.250,192.168.24.252; test ! -e {ARMED}; d=$(mktemp -d /tmp/ca-ten-wifi.XXXXXX); cd "$d"; cat > guard; chmod 500 guard; test "$(sha256sum guard | cut -d' ' -f1)" = {RULE_SHA}; now=$(cut -d. -f1 /proc/uptime); cat /proc/sys/kernel/random/boot_id; echo "$d"; echo "$((now+899))"; sh "$d/guard" arm {TAG}'''
        output=bundle.remote("39",cmd,data).splitlines()
        boot,stage,due=output[:3]
        a.receipt.write_text(json.dumps(dict(boot=boot,stage=stage,due=int(due)))+"\n")
        print(output[3])
    else:
        receipt=json.loads(a.receipt.read_text())
        if a.op=="status": print(check(receipt,0));return
        cmd=prefix(receipt)+f'''if [ -e "$state/ready" ]; then sh "$d/guard" stop {TAG}; fi; test -f "$state/done"; test ! -e "$state/ready"; if iptables -C INPUT -s 10.98.98.1/32 -d 10.98.98.2/32 -i wmbhsta0 -p tcp --dport 22 -m comment --comment wmesh-bhssh-{TAG} -j ACCEPT 2>/dev/null; then exit 1; fi; cd "$state"; rm -f boot done stop watch.log; cd /; rmdir "$state"; rm "$d/guard"; rmdir "$d"; echo lease_removed'''
        print(bundle.remote("39",cmd))
if __name__=="__main__":main()

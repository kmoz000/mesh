"""Keep only pinned, read-only artifacts between hardware faults."""
from pathlib import Path
import hashlib
import json
import re
import shlex
import subprocess

TOOLS = Path(__file__).resolve().parent
ELF_SHA = "f21fc9a711fa4c96bfd1e8e5fed1bf6579354b2181ae500d01be25edbebc9a32"
WAKE_SHA = "e34594c331ec65d6527bdb16d7f0c747ecefffe08c4a1042a3749357a5a42eb8"
WAKE_ARMS = {53124: ELF_SHA, 53125: WAKE_SHA, 53126: WAKE_SHA, 53127: ELF_SHA}
STREAM_SHA = "b9a7473796414c9de71727ee4156c800a11c43032c5ce0acceae1bcad73fec56"
HOSTS = {"38": ("/tmp/ca-roam10-38", "root@10.255.255.38"),
         "39": ("/tmp/ca-wired-rc4-flow-39", "root@192.168.24.252")}
IDENTITY = {
    "38": "test \"$(pidof cameshd)\" = 19472; cat /sys/class/net/wmbh0/ifindex /sys/class/net/wmbh0/address; pidof cameshd",
    "39": "set -- $SSH_CONNECTION; test \"$1,$3\" = 192.168.24.250,192.168.24.252; test \"$(pidof wmeshd)\" = 23267; cat /sys/class/net/wmbhsta0/ifindex /sys/class/net/wmbhsta0/address; pidof wmeshd",
}

def remote(n, cmd, data=None):
    mux, host = HOSTS[n]
    return subprocess.run(["ssh","-o","BatchMode=yes","-o","ConnectTimeout=5","-S",mux,host,
                           "set -eu; "+cmd],input=data,stdout=subprocess.PIPE,
                          timeout=150,check=True).stdout.decode()

def identity(n):
    return remote(n,IDENTITY[n]+"; cat /proc/sys/kernel/random/boot_id /sys/class/net/eth0/ifindex /sys/class/net/eth0/address /sys/class/net/eth0/carrier; sha256sum /etc/config/wireless /etc/config/network")

def sha(blob):
    return hashlib.sha256(blob).hexdigest()

def cache_path(entry):
    path=entry["path"]
    if not re.fullmatch(r"/tmp/ca-flow-cache\.[a-zA-Z0-9]{6}",path):
        raise ValueError("unexpected cache path")
    return path

def create(n, elf, stream, campaign):
    files={"stream":stream,"guard":(TOOLS/("root.sh" if n=="38" else "relay.sh")).read_bytes()}
    if n=="39":
        files["cameshd"]=elf
    baseline=identity(n)
    cache=remote(n,"umask 077; mktemp -d /tmp/ca-flow-cache.XXXXXX").strip()
    entry={"path":cache,"identity":baseline,"sha":{key:sha(val) for key,val in files.items()}}
    cache_path(entry)
    # Publish the recovery information before transfer, including partial startup.
    (campaign/("cache-"+n+".json")).write_text(json.dumps(entry))
    for name,data in files.items():
        import gzip
        remote(n,f"cd {cache}; umask 077; gzip -dc > {name}; chmod 500 {name}",gzip.compress(data))
    verify_files = checksum(entry)
    remote(n,f"cd {cache}; {verify_files}; chmod 500 {cache}")
    return entry

def permission(path, expected):
    owner_mode = "ls -ldn " + path + " | awk '{print $1, $3}'"
    return 'test "$(' + owner_mode + ')" = ' + shlex.quote(expected)


def checksum(entry):
    names=entry["sha"]
    if set(names) not in ({"stream","guard"},{"stream","guard","cameshd"}):
        raise ValueError("unexpected files in cache manifest")
    checks=[]
    for name,digest in names.items():
        if not re.fullmatch(r"[0-9a-f]{64}",digest):
            raise ValueError("invalid digest")
        checks.append(f'test ! -L {name}; '+permission(name, "-r-x------ 0")+"; "+
                      f'test "$(sha256sum {name} | cut -d\' \' -f1)" = {digest}')
    return "; ".join(checks)

def materialize(n, entry):
    cache=cache_path(entry); files=entry["sha"]; dest="/tmp/ca-service-wired-"+n
    if identity(n)!=entry["identity"]:
        raise RuntimeError("router identity changed; refusing artifact reuse")
    verify=checksum(entry)
    cmd=(f"umask 077; cd {cache}; test ! -L {cache}; {permission('.','dr-x------ 0')}; "
         f"{verify}; mkdir -m 700 {dest}; trap 'rm -f {dest}/guard {dest}/stream {dest}/cameshd {dest}/SHA256SUMS; rmdir {dest}' EXIT; cp {' '.join(files)} {dest}/; cd {dest}; {verify}; sh -n guard")
    if n=="39":
        manifest="".join(digest+"  "+dest+"/"+name+"\n" for name,digest in files.items())
        cmd+="; printf %s "+shlex.quote(manifest)+" >SHA256SUMS"
    return remote(n,cmd+"; trap - EXIT")

def remove(n,entry):
    c=cache_path(entry)
    if identity(n)!=entry["identity"]:
        raise RuntimeError("cache cleanup identity mismatch")
    files=" ".join(entry["sha"])
    checksum(entry) # validate allowed filenames before embedding them
    remote(n, f"test ! -L {c}; test \"$(ls -ldn {c} | awk '{{print $3}}')\" = 0; chmod 700 {c}; cd {c}; rm -f {files}; cd /; rmdir {c}")

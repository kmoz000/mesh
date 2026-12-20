"""Passive QSDK observations around the isolated service tuple."""
import shlex

def expression(port):
    if port not in (53124,53125,53126,53127):
        raise ValueError("unassigned diagnostic port")
    return (f"ip and tcp and ((src host 198.18.210.2 and src port {port} and "
            f"dst host 198.18.213.1 and dst port 54210) or (src host 198.18.213.1 "
            f"and src port 54210 and dst host 198.18.210.2 and dst port {port}))")

def names(node):
    return ("in","out") if node=="39" else ("vlan","backend","service")

def paths(node):
    return [f"diag-{name}.{suffix}" for name in names(node) for suffix in ("frames","log","pid")]

def start(node,port):
    d="/tmp/ca-service-wired-"+node
    commands=[f"set -eu; cd {d}"]
    for name in names(node):
        if node=="39":
            prefix=""; interface=f"-i any -Q {name}"; meta="cat /sys/class/net/wr3v/ifindex"
        else:
            ns="wr3svc" if name=="service" else "wr3gw"
            dev={"vlan":"wr3v","backend":"backend","service":"wr3gw"}[name]
            prefix=f"ip netns exec {ns} "
            interface=f"-i {dev}"
            meta=prefix+f"cat /sys/class/net/{dev}/ifindex /sys/class/net/{dev}/address"
        f=f"diag-{name}"; scope=shlex.quote(expression(port))
        cmd=prefix+f"tcpdump -p -nn -tt -e -vv -S -l -s 128 {interface} {scope}"
        # Verify the real interfaces and options; readiness comes from each live process.
        commands.extend([f"test ! -e {f}.pid",f"echo {name}; {meta}",
            f"{cmd} >{f}.frames 2>{f}.log </dev/null & echo $! >{f}.pid",
            f"i=0; until grep -q 'listening on' {f}.log; do kill -0 $(cat {f}.pid); i=$((i+1)); [ \"$i\" -lt 40 ]; usleep 100000; done"])
    return "; ".join(commands)

def admission(node,port):
    # Prove these are taps on the actual established flow before port power-down.
    expr=f"198.18.210.2.{port} > 198.18.213.1.54210"
    reply=f"198.18.213.1.54210 > 198.18.210.2.{port}"
    commands=["set -eu","cd /tmp/ca-service-wired-"+node]
    def flow(name,text):
        return "grep -F "+shlex.quote(text)+f" diag-{name}.frames | grep -Fq 'Flags [P.]'"
    for name in names(node):
        observed=[expr,reply] if node=="38" else [expr if name=="out" else reply]
        for text in observed:
            commands.append(f"i=0; until {flow(name,text)}; do i=$((i+1)); [ \"$i\" -lt 12 ]; usleep 100000; done")
        if node=="39":
            commands.append(f"if {flow(name,reply if name=='out' else expr)}; then exit 2; fi")
    commands.append("echo exact_tuple_direction_admitted")
    return "; ".join(commands)

def counters(node,port):
    # Named columns only: exclude unrelated socket tuples/profile content.
    ns="ip netns exec wr3svc " if node=="38" else ""
    key=f"{port:04X}"
    fmt="awk '$1==\"Tcp:\" && $2==\"RtoAlgorithm\"{for(i=2;i<=NF;i++) if($i==\"OutRsts\"||$i==\"EstabResets\") k[i]=$i;next} $1==\"Tcp:\" && $2~/^[0-9]+$/{for(i in k) print k[i],$i}'"
    match=f"awk '($2==\"02D212C6:{key}\" && $3==\"01D512C6:D3C2\") || ($2==\"01D512C6:D3C2\" && $3==\"02D212C6:{key}\") {{print \"socket_state\",$4,\"inode\",$10}}'"
    return "set -eu; cut -d' ' -f1 /proc/uptime; "+ns+"cat /proc/net/snmp | "+fmt+"; "+ns+"cat /proc/net/tcp | "+match

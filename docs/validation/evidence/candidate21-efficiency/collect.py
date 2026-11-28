#!/usr/bin/env python3
"""Read-only daemon baseline sampling on both T2s with a root ICMP probe."""
import json
import pathlib
import subprocess
import time

HERE = pathlib.Path(__file__).resolve().parent
ROOT = ["ssh", "-S", "/tmp/wmesh-root-underlay-ctl-20261128-resume", "-p", "22050", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "-o", "HostKeyAlias=10.255.255.38", "-o", "HostKeyAlgorithms=+ssh-rsa", "root@127.0.0.1"]
RELAY = ["ssh", "-S", "/tmp/wmesh-relay-ctl-20261128-resume", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "-o", "HostKeyAlgorithms=+ssh-rsa", "root@10.255.255.39"]
REMOTE = r'''p=$(pidof wmeshd); echo 'utc uptime pid ticks rss_kb hwm_kb threads rx_bytes tx_bytes boot_id elf_sha'; i=0; while [ "$i" -lt 50 ]; do u=$(cut -d' ' -f1 /proc/uptime); t=$(awk '{print $14+$15}' /proc/$p/stat); r=$(awk '/^VmRSS:/{print $2}' /proc/$p/status); h=$(awk '/^VmHWM:/{print $2}' /proc/$p/status); n=$(awk '/^Threads:/{print $2}' /proc/$p/status); x=$(cat /sys/class/net/wmbhsta0/statistics/rx_bytes 2>/dev/null || cat /sys/class/net/wmbh0/statistics/rx_bytes 2>/dev/null || echo NA); y=$(cat /sys/class/net/wmbhsta0/statistics/tx_bytes 2>/dev/null || cat /sys/class/net/wmbh0/statistics/tx_bytes 2>/dev/null || echo NA); b=$(cat /proc/sys/kernel/random/boot_id); s=$(sha256sum /usr/sbin/wmeshd | cut -d' ' -f1); echo "$(date -u +%Y-%m-%dT%H:%M:%SZ) $u $p $t $r $h $n $x $y $b $s"; i=$((i+1)); sleep 1; done'''

def launch(name, ssh):
    f = (HERE / f"{name}-samples.tsv").open("w")
    proc = subprocess.Popen(ssh + [REMOTE], stdout=f, stderr=subprocess.PIPE, text=True)
    return proc, f

def main():
    jobs = {name: launch(name, ssh) for name, ssh in (("root", ROOT), ("relay", RELAY))}
    start = time.time()
    time.sleep(10)
    probe = subprocess.run(ROOT + ["/tmp/t2-probe -source 10.98.98.1 -target 10.98.98.2 -interval 100ms -duration 30s -wait 1s -output /tmp/t2-efficiency-probe.json && cat /tmp/t2-efficiency-probe.json"], capture_output=True, text=True, timeout=40)
    (HERE / "probe.json").write_text(probe.stdout)
    (HERE / "probe-stderr.txt").write_text(probe.stderr)
    result = {"probe_exit": probe.returncode, "start_unix": start}
    for name, (proc, f) in jobs.items():
        try:
            err = proc.communicate(timeout=15)[1]
        finally:
            f.close()
        (HERE / f"{name}-stderr.txt").write_text(err)
        result[f"{name}_exit"] = proc.returncode
    result["end_unix"] = time.time()
    (HERE / "collection.json").write_text(json.dumps(result, indent=2) + "\n")
    print(json.dumps(result))

if __name__ == "__main__":
    main()

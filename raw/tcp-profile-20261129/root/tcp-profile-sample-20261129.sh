#!/bin/sh
out="$1"
i=0
while [ "$i" -lt 30 ]; do
  echo "=== $(date -u +%Y-%m-%dT%H:%M:%SZ) sample=$i ==="
  awk 'NR==1 {print "cpu", $0}' /proc/stat
  for p in $(pgrep -x iperf3); do awk -v p="$p" '{print "iperf_pid",p,"utime",$14,"stime",$15,"threads",$20}' /proc/$p/stat 2>/dev/null; done
  cat /proc/net/tcp
  i=$((i+1))
  sleep 1
done > "$out"

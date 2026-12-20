#!/bin/sh
set -eu
stage=/tmp/ca-congestion-holdout-39
case "${1:-}" in
check)
  test -f "$stage/boot-id"
  test "$(cat /proc/sys/kernel/random/boot_id)" = "$(cat "$stage/boot-id")"
  ip -4 addr show dev wmbhsta0 | grep -q 'inet 10.98.98.2/30'
  ip route get 10.98.98.1 from 10.98.98.2 | grep -q 'dev wmbhsta0'
  iw dev wmbhsta0 link | grep -q 'Connected to 02:03:7f:12:dd:df'
  for port in 5202 5203 5204 5205 5206; do
    if netstat -lnt 2>/dev/null | grep -q "10.98.98.2:$port "; then echo "occupied $port" >&2; exit 1; fi
  done
  echo check_ok
  ;;
start)
  "$0" check
  test ! -e "$stage/active"
  : > "$stage/active"
  iptables -I INPUT 1 -i wmbhsta0 -s 10.98.98.1/32 -d 10.98.98.2/32 -p tcp --dport 5202:5206 -j ACCEPT
  "$stage/fieldprobe" server > "$stage/echo.log" 2>&1 & echo $! > "$stage/echo.pid"
  for port in 5202 5203 5204 5205; do
    iperf3 -s -B 10.98.98.2 -p "$port" > "$stage/iperf-$port.log" 2>&1 & echo $! > "$stage/iperf-$port.pid"
  done
  ( sleep 330; "$0" stop ) > "$stage/watch.log" 2>&1 & echo $! > "$stage/watch.pid"
  sleep 1
  for port in 5202 5203 5204 5205 5206; do
    netstat -lnt 2>/dev/null | grep -q "10.98.98.2:$port " || { "$0" stop; echo "not listening $port" >&2; exit 1; }
  done
  echo listeners_ready
  ;;
stop)
  while iptables -C INPUT -i wmbhsta0 -s 10.98.98.1/32 -d 10.98.98.2/32 -p tcp --dport 5202:5206 -j ACCEPT 2>/dev/null; do
    iptables -D INPUT -i wmbhsta0 -s 10.98.98.1/32 -d 10.98.98.2/32 -p tcp --dport 5202:5206 -j ACCEPT
  done
  for name in echo 5202 5203 5204 5205; do
    case "$name" in echo) file="$stage/echo.pid";; *) file="$stage/iperf-$name.pid";; esac
    test -f "$file" || continue
    pid=$(cat "$file")
    case "$pid" in ''|*[!0-9]*) continue;; esac
    cmd=$(tr '\000' ' ' < "/proc/$pid/cmdline" 2>/dev/null || true)
    case "$name:$cmd" in
      echo:*"$stage/fieldprobe server"*) kill "$pid" 2>/dev/null || true;;
      5202:*"iperf3 -s -B 10.98.98.2 -p 5202"*) kill "$pid" 2>/dev/null || true;;
      5203:*"iperf3 -s -B 10.98.98.2 -p 5203"*) kill "$pid" 2>/dev/null || true;;
      5204:*"iperf3 -s -B 10.98.98.2 -p 5204"*) kill "$pid" 2>/dev/null || true;;
      5205:*"iperf3 -s -B 10.98.98.2 -p 5205"*) kill "$pid" 2>/dev/null || true;;
    esac
  done
  rm -f "$stage/active"
  echo stopped
  ;;
*) echo 'usage: stage {check|start|stop}' >&2; exit 2;;
esac

#!/bin/sh
# Bounded private 5 GHz service endpoints; never changes default route or radio.
set -eu
umask 077
stage=/tmp/camesh-roam-root.cpNdKE
iface=csta5
source=198.18.88.1
localip=198.18.88.2
rule() { iptables "$1" INPUT -i "$iface" -s "$source/32" -d "$localip/32" -p tcp --dport "$2" -j ACCEPT; }
case "${1:-}" in
check)
  test "$(cat /proc/sys/kernel/random/boot_id)" = ca6c9a17-1b59-4e82-9844-dee69d2c5a70
  test -f "$stage/air/ifindex"
  test ! -e "$stage/air/restored"
  test "$(cat /sys/class/net/$iface/ifindex)" = "$(cat "$stage/air/ifindex")"
  ip -o -4 addr show dev "$iface" | grep -Fq "inet $localip/30 "
  ip route get "$source" from "$localip" | grep -q "dev $iface"
  wpa_cli -p "$stage/air/ctrl" -i "$iface" status | grep -qx 'bssid=0e:03:7f:12:41:41'
  test "$(cat /sys/class/net/$iface/address)" = 06:03:7f:12:46:46
  for p in 5202 5206; do
    ! netstat -lnt 2>/dev/null | grep -q "$localip:$p "
    ! rule -C "$p" >/dev/null 2>&1
  done
  echo service_preflight_ok
  ;;
start)
  "$0" check
  test ! -e "$stage/service.active"
  cat /sys/class/net/$iface/ifindex > "$stage/service.ifindex"
  : > "$stage/service.active"
  trap 'rc=$?; trap - EXIT; if [ "$rc" -ne 0 ]; then "$0" stop || :; fi' EXIT
  rule -I 5202
  rule -I 5206
  "$stage/probe" server > "$stage/probe.log" 2>&1 & echo $! > "$stage/probe.pid"
  iperf3 -s -B "$localip" -p 5202 > "$stage/iperf.log" 2>&1 & echo $! > "$stage/iperf.pid"
  ( sleep 155; "$0" stop ) > "$stage/service-watch.log" 2>&1 & echo $! > "$stage/service-watch.pid"
  sleep 1
  for p in 5202 5206; do netstat -lnt 2>/dev/null | grep -q "$localip:$p "; done
  trap - EXIT
  echo service_ready_watch_155s
  ;;
stop)
  for p in 5202 5206; do
    while rule -C "$p" >/dev/null 2>&1; do rule -D "$p"; done
  done
  for name in probe iperf; do
    file="$stage/$name.pid"
    test -f "$file" || continue
    pid=$(cat "$file")
    case "$pid" in ''|*[!0-9]*) continue;; esac
    cmd=$(tr '\000' ' ' < "/proc/$pid/cmdline" 2>/dev/null || true)
    case "$name:$cmd" in
      probe:*"$stage/probe server"*) kill "$pid" 2>/dev/null || true;;
      iperf:*"iperf3 -s -B $localip -p 5202"*) kill "$pid" 2>/dev/null || true;;
    esac
  done
  rm -f "$stage/service.active"
  echo service_stopped
  ;;
*) echo 'usage: service {check|start|stop}' >&2; exit 2;;
esac

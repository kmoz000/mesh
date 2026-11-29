#!/bin/sh
# Bounded, read-only station/host snapshots. The caller supplies a tmpfs path.
set -u
role=$1
out=$2
case "$role" in
  root) radio=wmbh0; peer=00:03:7f:12:1b:1b ;;
  relay) radio=wmbhsta0; peer= ;;
  *) exit 2 ;;
esac
n=0
while [ "$n" -lt 660 ]; do
  n=$((n + 1))
  {
    printf 'SAMPLE %s uptime=' "$n"
    cut -d' ' -f1 /proc/uptime
    date -u '+UTC %Y-%m-%dT%H:%M:%SZ'
    iw dev "$radio" info
    if [ "$role" = root ]; then
      iw dev "$radio" station get "$peer"
    else
      iw dev "$radio" link
      wpa_cli -i "$radio" status
    fi
    cat /proc/stat | head -5
    for c in rx_bytes tx_bytes rx_dropped tx_dropped rx_errors tx_errors; do
      printf 'netdev %s=' "$c"
      cat "/sys/class/net/$radio/statistics/$c"
    done
    tc -s qdisc show dev "$radio"
    printf 'END_SAMPLE %s\n' "$n"
  } >> "$out" 2>&1
  usleep 500000
done

#!/bin/sh
# A socket on "any" stays subscribed across a tested VLAN's link-down event.
# The BPF filter selects only that ifindex and the original application tuple.
set -eu
umask 077
case "${1:-}" in in|out) side=$1 ;; *) exit 2 ;; esac
case "${2:-}" in 5311[89]|5312[0-7]) port=$2 ;; *) exit 2 ;; esac
index=$(cat /sys/class/net/wr3v/ifindex)
case "$index" in ''|*[!0-9]*) exit 2 ;; esac
[ "$index" -gt 0 ]
scope="ifindex $index and ip and tcp and ((src host 198.18.210.2 and src port $port and dst host 198.18.213.1 and dst port 54210) or (src host 198.18.213.1 and src port 54210 and dst host 198.18.210.2 and dst port $port))"
# Explicit compilation makes unsupported Linux cooked filters a setup refusal.
tcpdump -d -p -Q "$side" -i any "$scope" >/dev/null
echo "ifindex=$index direction=$side source_port=$port service_port=54210" >&2
# Default text decoding retains TCP metadata and excludes application bytes.
exec tcpdump -p -Q "$side" -i any -l -tt -nn -S "$scope"

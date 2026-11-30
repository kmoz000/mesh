#!/bin/sh
# Read-only per-second process accounting on a T2. Output is CSV in tmpfs.
set -eu
label=${1:?label}
seconds=${2:?seconds}
out=${3:?output}
case "$label" in idle|load) ;; *) exit 2;; esac
case "$seconds" in ''|*[!0-9]*) exit 2;; esac
[ "$seconds" -ge 1 ] && [ "$seconds" -le 120 ] || exit 2
case "$out" in /tmp/wmesh-efficiency-*.csv) ;; *) exit 2;; esac
pid=$(pidof wmeshd)
case "$pid" in ''|*' '*) exit 2;; esac
boot=$(cat /proc/sys/kernel/random/boot_id)
hash=$(sha256sum "/proc/$pid/exe" | awk '{print $1}')
cores=$(awk '/^cpu[0-9]+ / {n++} END {print n}' /proc/stat)
[ "$cores" -gt 0 ] || exit 2
{
    printf '# label=%s boot=%s pid=%s hash=%s cores=%s start_utc=%s\n' "$label" "$boot" "$pid" "$hash" "$cores" "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    printf 'uptime_s,utime_ticks,stime_ticks,cpu_total_ticks,rss_kb,peak_kb,fds,threads\n'
    n=0
    while [ "$n" -le "$seconds" ]; do
        [ "$(cat /proc/sys/kernel/random/boot_id)" = "$boot" ] || exit 3
        [ "$(pidof wmeshd)" = "$pid" ] || exit 3
        uptime=$(awk '{print $1}' /proc/uptime)
        set -- $(awk '{print $14, $15}' "/proc/$pid/stat")
        total=$(awk '$1=="cpu" {for (i=2;i<=9;i++) s+=$i; print s}' /proc/stat)
        rss=$(awk '/^VmRSS:/ {print $2}' "/proc/$pid/status")
        peak=$(awk '/^VmHWM:/ {print $2}' "/proc/$pid/status")
        threads=$(awk '/^Threads:/ {print $2}' "/proc/$pid/status")
        fds=$(ls "/proc/$pid/fd" | wc -l)
        printf '%s,%s,%s,%s,%s,%s,%s,%s\n' "$uptime" "$1" "$2" "$total" "$rss" "$peak" "$fds" "$threads"
        [ "$n" -eq "$seconds" ] && break
        n=$((n+1))
        sleep 1
    done
    [ "$(sha256sum "/proc/$pid/exe" | awk '{print $1}')" = "$hash" ] || exit 3
    printf '# end_utc=%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
} > "$out"

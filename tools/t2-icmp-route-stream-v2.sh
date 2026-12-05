#!/bin/sh
# Read-only .51 route/ICMP samples to the root-owned 10.98.98.1.
# Usage: script EXPECTED_BOOT EXPECTED_SCRIPT_SHA256 DURATION_20_TO_60 /tmp/wmesh-icmp-route-ID
set -eu
export LC_ALL=C
dest=10.98.98.1
boot_file=/proc/sys/kernel/random/boot_id
uptime_file=/proc/uptime

die() { echo "BLOCK: $*" >&2; exit 2; }
mono_ms() {
    awk '{ split($1,a,"."); printf "%.0f\n", a[1]*1000 + substr(a[2] "000",1,3) }' "$uptime_file"
}
field() {
    printf '%s\n' "$1" | awk -v key="$2" '{ for (i=1;i<NF;i++) if ($i==key) { print $(i+1); exit } }'
}
rtt_ms() {
    printf '%s\n' "$1" | awk '{ for (i=1;i<=NF;i++) if ($i ~ /^time=/) { sub(/^time=/,"",$i); if ($i ~ /^[0-9]+(\.[0-9]+)?$/) { print $i; exit } } }'
}

[ "$#" -eq 4 ] || die wrong_arguments
expected_boot=$1
expected_sha=$2
duration=$3
state=$4
case "$duration" in ''|*[!0-9]*) die invalid_duration;; esac
[ "$duration" -ge 20 ] && [ "$duration" -le 60 ] || die duration_out_of_range
case "$expected_boot" in *[!a-f0-9-]*|'') die invalid_boot_id;; esac
case "$expected_sha" in *[!a-f0-9]*|'') die invalid_sha;; esac
[ "${#expected_sha}" -eq 64 ] || die invalid_sha_length
case "$state" in /tmp/wmesh-icmp-route-*) :;; *) die state_path_not_allowed;; esac
leaf=${state#/tmp/wmesh-icmp-route-}
case "$leaf" in ''|*[!A-Za-z0-9_-]*|*/*) die state_name_invalid;; esac
[ "$(id -u)" = 0 ] || die root_required
[ -f "$0" ] && [ ! -L "$0" ] || die script_not_regular
script_meta=$(stat -c '%u:%a' "$0") || die script_stat_failed
case "$script_meta" in 0:700|0:500) :;; *) die script_owner_or_mode_invalid;; esac
[ -f "$boot_file" ] && [ -f "$uptime_file" ] || die missing_proc
actual_sha=$(sha256sum "$0" | awk '{print $1}') || die sha_read_failed
[ "$actual_sha" = "$expected_sha" ] || die script_hash_mismatch
boot=$(cat "$boot_file") || die boot_unreadable
[ "$boot" = "$expected_boot" ] || die boot_mismatch
command -v ip >/dev/null 2>&1 || die ip_missing
command -v ping >/dev/null 2>&1 || die ping_missing
command -v usleep >/dev/null 2>&1 || die usleep_missing
usleep 200000 >/dev/null 2>&1 || die usleep_unsupported
start=$(mono_ms) || die monotonic_unreadable
case "$start" in ''|*[!0-9]*) die monotonic_invalid;; esac
deadline=$((start + duration * 1000))
umask 077
mkdir -m 700 "$state" || die state_exists_or_unwritable
out=$state/samples.csv
set -C
exec 3> "$out" || die output_exists_or_unwritable
set +C
printf '%s\n' 'seq,start_utc,start_mono_ms,route_end_mono_ms,end_mono_ms,end_utc,route_result,dev,src,via,probe_mode,ping_result,ping_rc,rtt_ms' >&3 || die csv_header_failed
printf 'ready=1 destination=%s boot=%s duration_s=%s deadline_mono_ms=%s csv=%s\n' "$dest" "$boot" "$duration" "$deadline" "$out" >&2

seq=0
replies=0
losses=0
while :; do
    now=$(mono_ms) || die monotonic_unreadable
    [ "$now" -lt "$deadline" ] || break
    [ "$(cat "$boot_file")" = "$boot" ] || die boot_changed
    utc_start=$(date -u +%Y-%m-%dT%H:%M:%SZ) || die utc_unreadable
    sample_start=$now
    if route=$(ip -4 route get "$dest" 2>&1); then route_result=ok; else route_result=failed; fi
    route_end=$(mono_ms) || die monotonic_unreadable
    dev=$(field "$route" dev)
    src=$(field "$route" src)
    via=$(field "$route" via)
    [ -n "$dev" ] || dev=-
    [ -n "$src" ] || src=-
    [ -n "$via" ] || via=-
    if [ "$((deadline - route_end))" -lt 1000 ]; then
        probe_mode=skipped
        ping_result=deadline_no_probe
        ping_rc=-
        rtt=-
    else
    case "$route_result:$dev:$src:$via" in
        ok:wmbhsta0:10.98.99.2:10.98.99.1|ok:wmbhsta1:10.99.99.2:10.99.99.1)
            probe_mode=bound
            if ping_output=$(ping -I "$dev" -n -c 1 -W 1 "$dest" 2>&1); then ping_rc=0; else ping_rc=$?; fi
            rtt=$(rtt_ms "$ping_output")
            if [ "$ping_rc" -eq 0 ] && [ -n "$rtt" ]; then
                ping_result=reply
                replies=$((replies + 1))
            elif [ "$ping_rc" -eq 0 ]; then
                ping_result=reply_unparsed
                losses=$((losses + 1))
            else
                ping_result=no_reply
                losses=$((losses + 1))
            fi
            ;;
        *)
            probe_mode=skipped
            ping_result=route_rejected
            ping_rc=-
            rtt=-
            ;;
    esac
    fi
    case "$dev$src$via" in *','*) die route_field_not_csv_safe;; esac
    [ -n "$rtt" ] || rtt=-
    sample_end=$(mono_ms) || die monotonic_unreadable
    utc_end=$(date -u +%Y-%m-%dT%H:%M:%SZ) || die utc_unreadable
    printf '%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s\n' \
        "$seq" "$utc_start" "$sample_start" "$route_end" "$sample_end" "$utc_end" \
        "$route_result" "$dev" "$src" "$via" "$probe_mode" "$ping_result" "$ping_rc" "$rtt" >&3 || die csv_write_failed
    seq=$((seq + 1))
    [ "$sample_end" -lt "$deadline" ] || break
    usleep 200000
done
exec 3>&-
printf 'icmp_route_summary samples=%s replies=%s losses=%s boot=%s csv=%s\n' "$seq" "$replies" "$losses" "$boot" "$out" >&2

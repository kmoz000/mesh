set -eu
umask 077
s=$(pwd -P)
case "$s" in /tmp/camesh-bh6-rps.??????) ;; *) exit 2;; esac
[ "$(stat -c '%u:%a' "$s")" = 0:700 ]
base=/sys/class/net/wmbh0
qs='rx-0 rx-1 rx-2 rx-3'
identify(){ cat /proc/sys/kernel/random/boot_id "$base/ifindex" "$base/address" /sys/devices/system/cpu/online; readlink "$base/phy80211"; readlink "$base/master"; sha256sum /etc/config/wireless; }
healthy(){ [ "$(cat /sys/class/net/eth0/carrier)" = 1 ] && ip route get 192.168.24.252 | grep -q ' dev eth0 ' && ip route get 10.98.98.2 from 10.98.98.1 | grep -q ' dev br-lan ' && ping -I 10.98.98.1 -c1 -W1 10.98.98.2 >/dev/null; }
masks(){ for q in $qs; do printf '%s ' "$q"; cat "$base/queues/$q/rps_cpus"; done; }
restore(){
    (
    exec 9>lock; flock -x 9
    [ "$(identify)" = "$(cat ident)" ]
    for q in $qs; do
        p="$base/queues/$q/rps_cpus"
        old=$(awk -v q="$q" '$1==q{print $2}' original)
        now=$(cat "$p")
        if [ "$now" = b ]; then printf '%s\n' "$old" > "$p" || :; [ "$(cat "$p")" = "$old" ] || exit 3; elif [ "$now" != "$old" ]; then echo "unexpected externally changed $q $now" >&2; exit 3; fi
    done
    [ "$(masks)" = "$(cat original)" ]
    : > restored
    )
}
case "$1" in
start)
    [ ! -e ident ] && [ "$(cat /sys/devices/system/cpu/online)" = 0-3 ]
    [ "$(cat "$base/address")" = 02:03:7f:12:dd:df ]
    [ "$(basename "$(readlink "$base/master")")" = br-lan ]
    healthy
    identify >ident; masks >original
    for q in $qs; do [ "$(cat "$base/queues/$q/rps_cpus")" = 0 ]; [ "$(cat "$base/queues/$q/rps_flow_cnt")" = 0 ]; done
    echo "$(( $(cut -d. -f1 /proc/uptime) + 195 ))" >due
    nohup sh ./guard watch </dev/null >watch.log 2>&1 & owner=$!
    i=0; until [ -f ready ] && [ "$(cat ready)" = "$owner" ] && kill -0 "$owner"; do i=$((i+1)); [ "$i" -lt 4 ]; sleep 1; done
    echo "armed watchdog=$owner until=$(cat due)";;
apply)
    (
    exec 9>lock; flock -x 9
    [ ! -e restored ]; [ ! -e attempted ]; [ "$(identify)" = "$(cat ident)" ]
    [ "$(masks)" = "$(cat original)" ] && healthy && kill -0 "$(cat ready)" && [ "$(cut -d. -f1 /proc/uptime)" -lt "$(( $(cat due) - 20 ))" ]
    : > attempted
    for q in $qs; do echo b > "$base/queues/$q/rps_cpus" || exit 2; [ "$(cat "$base/queues/$q/rps_cpus")" = b ] || exit 2; done
    : > applied
    ) || { restore; exit 3; }
    masks;;
restore) restore; masks;;
watch)
    echo "$$" >ready
    while [ "$(cut -d. -f1 /proc/uptime)" -lt "$(cat due)" ] && [ ! -e restored ]; do
        if [ -e applied ]; then healthy || break; fi
        sleep 1
    done
    restore;;
*) exit 2;;
esac

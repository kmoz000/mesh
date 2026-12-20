#!/bin/sh
# Run in a fresh Linux container as root with this directory mounted at /src.
set -eu
case "${1:-24}" in
24) band=24; stock=ath0; phy=phy0; width=20; base=2462; target=2417; offset=0; mode=ht;;
5) band=5; stock=ath1; phy=phy2; width=80; base=5580; target=5745; offset=1; mode=vht;;
*) exit 2;;
esac
export stock width offset mode
dir=/tmp/camesh-relay-${band}ghz-csa
mkdir -m 700 "$dir"
mkdir -p /fixture/$stock /fixture/wmbhsta0 /fixture/bin
sed -e 's|/sys/class/net/|/fixture/|g' -e 's|/etc/config/wireless|/fixture/wireless|g' /src/t2-relay-24ghz-csa.sh > "$dir/guard"
chmod 700 "$dir/guard"
echo 22 >/fixture/$stock/ifindex
echo 00:03:7f:12:83:83 >/fixture/$stock/address
ln -s "$phy" /fixture/$stock/phy80211
ln -s phy3 /fixture/wmbhsta0/phy80211
ln -s br-service /fixture/$stock/master
touch /fixture/wireless
echo "$base" >/fixture/freq
cat >/fixture/bin/hostapd_cli <<'MOCK'
#!/bin/sh
shift 4
case "$1" in
status)
  echo state=ENABLED
  echo "freq=$(cat /fixture/freq)"
  echo beacon_int=100
  echo "secondary_channel=$offset"
  echo ieee80211n=1
  echo ieee80211ax=1
  echo ieee80211be=1
  echo 'bssid[0]=00:03:7f:12:83:83'
  echo "num_sta[0]=$(cat /fixture/stations)"
  ;;
driver_flags) echo AP_CSA;;
all_sta) [ ! -e /fixture/failread ];;
chan_switch) [ "$4 $5 $6 $7" = "sec_channel_offset=$offset center_freq1=$(( $3 + offset*30 )) bandwidth=$width $mode" ] || exit 2; echo "$3" >>/fixture/switches; echo "$3" >/fixture/freq; echo OK;;
*) exit 1;;
esac
MOCK
cat >/fixture/bin/iw <<'MOCK'
#!/bin/sh
case "$2:$3" in
"$stock":info) f=$(cat /fixture/freq); echo "($f MHz), width: $width MHz, center1: $((f+offset*30)) MHz";;
"$stock":station) exit 0;;
wmbhsta0:link) echo 'Connected to 02:03:7f:12:dd:df';;
*) exit 1;;
esac
MOCK
cat >/fixture/bin/cfg80211tool <<'MOCK'
#!/bin/sh
[ "$2" = get_cac_state ] || exit 1
if [ -e /fixture/cac ]; then echo get_cac_state:1; else echo get_cac_state:0; fi
MOCK
cat >/fixture/bin/wlanconfig <<'MOCK'
#!/bin/sh
echo 'ADDR AID CHAN'
if [ -e /fixture/vendorpeer ]; then echo '02:00:00:00:00:01 1 149'; fi
MOCK
echo '#!/bin/sh' >/fixture/bin/ip
echo 'echo "10.98.98.1 from 10.98.98.2 dev wmbhsta0"' >>/fixture/bin/ip
echo '#!/bin/sh' >/fixture/bin/ping
chmod +x /fixture/bin/*
export PATH="/fixture/bin:$PATH" SSH_CONNECTION='192.168.24.250 5555 192.168.24.252 22'
echo 1 >/fixture/stations
if "$dir/guard" start 8 || [ -e /fixture/switches ]; then exit 1; fi
echo 0 >/fixture/stations
touch /fixture/failread
if "$dir/guard" start 8 || [ -e /fixture/switches ]; then exit 1; fi
rm /fixture/failread
if [ "$width" = 80 ]; then
    touch /fixture/vendorpeer
    if "$dir/guard" start 8 || [ -e /fixture/switches ]; then exit 1; fi
    rm /fixture/vendorpeer
    touch /fixture/cac
    if "$dir/guard" start 8 || [ -e /fixture/switches ]; then exit 1; fi
    rm /fixture/cac
fi
"$dir/guard" start 8 &
runner=$!
tries=0
until [ "$(cat /fixture/freq)" = "$target" ]; do tries=$((tries+1)); [ "$tries" -lt 7 ] || exit 1; sleep 1; done
kill -KILL "$runner"
wait "$runner" 2>/dev/null || true
tries=0
until [ -e "$dir/trial/restored" ]; do tries=$((tries+1)); [ "$tries" -lt 24 ] || exit 1; sleep 1; done
[ "$(cat /fixture/freq)" = "$base" ]
[ "$(cat /fixture/switches)" = "$(printf '%s\n%s' "$target" "$base")" ]
echo 'PASS occupied stock AP, failed station readback, and watchdog restore after controller SIGKILL'

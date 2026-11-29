#!/bin/sh
# Run in a fresh Linux container as root with this directory mounted at /src.
set -eu
dir=/tmp/camesh-relay-24ghz-csa
mkdir -m 700 "$dir"
mkdir -p /fixture/ath0 /fixture/wmbhsta0 /fixture/bin
sed -e 's|/sys/class/net/|/fixture/|g' -e 's|/etc/config/wireless|/fixture/wireless|g' /src/t2-relay-24ghz-csa.sh > "$dir/guard"
chmod 700 "$dir/guard"
echo 22 >/fixture/ath0/ifindex
echo 00:03:7f:12:83:83 >/fixture/ath0/address
ln -s phy0 /fixture/ath0/phy80211
ln -s phy3 /fixture/wmbhsta0/phy80211
ln -s br-service /fixture/ath0/master
touch /fixture/wireless
echo 2462 >/fixture/freq
cat >/fixture/bin/hostapd_cli <<'MOCK'
#!/bin/sh
shift 4
case "$1" in
status)
  echo state=ENABLED
  echo "freq=$(cat /fixture/freq)"
  echo beacon_int=100
  echo secondary_channel=0
  echo ieee80211n=1
  echo ieee80211ax=1
  echo ieee80211be=1
  echo 'bssid[0]=00:03:7f:12:83:83'
  echo "num_sta[0]=$(cat /fixture/stations)"
  ;;
driver_flags) echo AP_CSA;;
all_sta) [ ! -e /fixture/failread ];;
chan_switch) echo "$3" >>/fixture/switches; echo "$3" >/fixture/freq; echo OK;;
*) exit 1;;
esac
MOCK
cat >/fixture/bin/iw <<'MOCK'
#!/bin/sh
case "$2:$3" in
ath0:info) f=$(cat /fixture/freq); echo "($f MHz), width: 20 MHz, center1: $f MHz";;
ath0:station) exit 0;;
wmbhsta0:link) echo 'Connected to 02:03:7f:12:dd:df';;
*) exit 1;;
esac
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
"$dir/guard" start 8 &
runner=$!
tries=0
until [ "$(cat /fixture/freq)" = 2417 ]; do tries=$((tries+1)); [ "$tries" -lt 7 ] || exit 1; sleep 1; done
kill -KILL "$runner"
wait "$runner" 2>/dev/null || true
tries=0
until [ -e "$dir/trial/restored" ]; do tries=$((tries+1)); [ "$tries" -lt 24 ] || exit 1; sleep 1; done
[ "$(cat /fixture/freq)" = 2462 ]
[ "$(cat /fixture/switches)" = "$(printf '2417\n2462')" ]
echo 'PASS occupied stock AP, failed station readback, and watchdog restore after controller SIGKILL'

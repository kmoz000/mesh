set -eu
cd "$1"
side=$2
case "$side" in a) target=b;; b) target=a;; *) exit 2;; esac
src=$(sed -n 's/^ENDPOINT iface=\([^ ]*\).*/\1/p' "$side.log")
dst=$(sed -n 's/^ENDPOINT iface=\([^ ]*\).*/\1/p' "$target.log")
tcp_count(){
 awk '/198.18.88.2\.[0-9]+ > 198.18.88.1.5201: Flags \[S\]/{s++} /198.18.88.1.5201 > 198.18.88.2\.[0-9]+: Flags \[S\.\]/{a++} END{print s+0,a+0}' "$1.packets"
}
echo "pre_counter $src $(tcp_count "$src")"
echo "pre_counter $dst $(tcp_count "$dst")"
sh invite invite "$side"
start=$(cut -d' ' -f1 /proc/uptime)
i=0
while [ "$i" -lt 55 ]; do
 state=$(sh invite inspect)
 if echo "$state" | awk -v s="$target" '$1=="a"||$1=="b" {side=$1}; /^flags=/ && side==s && /AUTHORIZED/ && /MFP/ {ok=1} END{exit !ok}'; then
  echo "target_authorized uptime=$(cut -d' ' -f1 /proc/uptime) invite_checked=$start"
  echo "$state"
  sleep 1
  break
 fi
 usleep 80000
 i=$((i+1))
done
echo "post_counter $src $(tcp_count "$src")"
echo "post_counter $dst $(tcp_count "$dst")"
cat btm-events

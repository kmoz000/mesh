#!/bin/sh
# Disposable guest only, with no physical device attachment.
set -eu
umask 077
d=${1:?private guest stage}
client=cmpdiag-c-$$; server=cmpdiag-s-$$
c() { ip netns exec "$client" "$@"; }
s() { ip netns exec "$server" "$@"; }
clean() {
    for ns in "$client" "$server"; do
        [ -e "/var/run/netns/$ns" ] || continue
        for pid in $(ip netns pids "$ns"); do kill "$pid" 2>/dev/null || true; done
        ip netns del "$ns"
    done
}
ip netns add "$client"; trap clean EXIT
ip netns add "$server"
c ip link add wr3v type veth peer name endpoint; c ip link set endpoint netns "$server"
c ip link set lo up; s ip link set lo up; c ip link set wr3v up; s ip link set endpoint up
c ip addr add 198.18.210.2/32 dev wr3v; s ip addr add 198.18.213.1/32 dev endpoint
c ip route add 198.18.213.1/32 dev wr3v; s ip route add 198.18.210.2/32 dev endpoint
ip netns exec "$client" sh "$d/watch.sh" in 53124 > "$d/in.frames" 2>"$d/in.log" & ipid=$!
ip netns exec "$client" sh "$d/watch.sh" out 53124 > "$d/out.frames" 2>"$d/out.log" & opid=$!
for f in in out; do
    n=0
    until grep -q 'listening on any' "$d/$f.log"; do n=$((n+1)); [ "$n" -lt 50 ]; sleep .1; done
done
probe() {
    if "$@" >"$d/dial.log" 2>&1; then return 1; fi
    grep -q 'connection refused' "$d/dial.log"
}
# A standard TCP connect to a closed guest-local port receives a kernel RST.
probe c "$d/stream" -endpoint 198.18.213.1:54210 -source 198.18.210.2:53124 -count 1
c ip link set wr3v down
kill -0 "$ipid"; kill -0 "$opid"
c ip link set wr3v up
c ip route replace 198.18.213.1/32 dev wr3v
probe c "$d/stream" -endpoint 198.18.213.1:54210 -source 198.18.210.2:53124 -count 1
probe s "$d/stream" -endpoint 198.18.210.2:53124 -source 198.18.213.1:54210 -count 1
sleep .4
kill -TERM "$ipid" "$opid"
wait "$ipid"; wait "$opid"
test "$(grep -c 'Flags \[R' "$d/in.frames")" = 2
test "$(grep -c 'Flags \[R' "$d/out.frames")" = 1
grep '198.18.213.1.54210 > 198.18.210.2.53124: Flags \[R' "$d/in.frames"
grep '198.18.210.2.53124 > 198.18.213.1.54210: Flags \[R' "$d/out.frames"
echo 'Two incoming kernel resets, before and after link-down, and one outgoing reset; same two observers throughout.'

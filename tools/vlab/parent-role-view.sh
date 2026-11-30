# Optional mount/runtime composition for the cohosted hwsim guest fixture.
# The firmware receipt format is a test fixture here. Each kernel ifindex, MAC,
# hostapd socket, association and forwarded path comes from its live guest VIF.
role_ap_socket(){
	case "$1" in ath4) echo wifi6;; ath5) echo wifi7;; ath6|ath7) echo wifi5;; *) echo "$2";; esac
}
pin_actor()(
	r=$1; shift
	set -- "$@"
	args=
	for vif in "$@"; do
		radio=$(role_ap_socket "$vif" '')
		idx=$(rolecmd "$r" cat "/sys/class/net/$vif/ifindex")
		mac=$(rolecmd "$r" cat "/sys/class/net/$vif/address")
		# The normal daemon additionally checks generated config, live BSSID,
		# station authorization and the numeric AP receipt for each observation.
		args="$args $vif $radio $idx $mac"
	done
	old=$(cat "$stage/$r/pid")
	nsenter -m -n -t "$old" "$view" $args -- /bin/sh -ec '
		echo $$ >"$1"
		exec sleep 900' sh "$stage/$r/actor-pid" >"$stage/$r/view.log" 2>&1 </dev/null &
	waitcmd 25 test -s "$stage/$r/actor-pid" || { cat "$stage/$r/view.log"; return 1; }
	mv "$stage/$r/actor-pid" "$stage/$r/pid"
	actual=$(rolecmd "$r" sh -c 'for s in /var/run/hostapd-*/*; do [ ! -S "$s" ] || basename "$s"; done' | sort | xargs)
	test "$actual" = "$*"
	rolecmd "$r" sh -c 'test ! -e /var/run/chassis-sentinel'
	echo "actor=$r pinned_bsses=${actual:-none} original_namespace=$old"
)

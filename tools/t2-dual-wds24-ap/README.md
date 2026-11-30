# Bounded private WDS APs on the relay T2

The exact stage path selects the fixture. The existing
`/tmp/camesh-dual-wds24-ap` stage runs one 2.4 GHz AP. The
`/tmp/camesh-split-wds-ap` stage runs one 2.4 GHz and one 5 GHz AP with
private SSID `ca-split-wds` and shared bridge `br-c24w`. A private veth
behind that bridge carries both test IP addresses inside a dedicated network
namespace. The test therefore exercises forwarding without depending on
INPUT permissions for new bridges in the stock host firewall. The split fixture
requires prior successful station admission on the other chassis.

Stage the guard as `guard`, the ARM64 holder as `hold`, the daemon as
`cameshd`, and the shipped helper as `wmeshd-root-ap`. Each file and the
directory must be root-owned mode 0700. Both hosts use the same temporary
64-hex secret. Provide it as `sae`, root-owned mode 0600.

Run the existing relay CSA guards at their exact 2.4 and 5 GHz paths in
separate sessions from the verified Ethernet management hop. Their
`start 75` actions stay in the foreground through channel restoration. Once
both have confirmed alignment, `guard start` arms two detached watchers,
creates the shared bridge and starts a supervised helper per band.
The AP deadline is 30 seconds ahead of the earlier CSA deadline.
The ready file publishes `ifname` and `bssid` for 2417 MHz/20 MHz plus
`five_ifname` and `five_bssid` for 5745 MHz/80 MHz. Guard startup alone
does not establish peer authorization or transit.

After the .38 station owner supplies both actual station MACs and the source MACs of the endpoints behind their bridges
and verifies its local service, run the following command on .39. Its two
reverse ICMP tests use the independent 198.18.54.1→.2 and 198.18.55.1→.2
addresses. The fixture checks hostapd MFP/WDS authorization, the kernel
station table, each neighbor MAC and the dynamic FDB entry on the expected
distinct WDS child. All endpoint, station, bridge and AP MAC addresses must be distinct.

```sh
/tmp/camesh-split-wds-ap/guard verify "$sta24" "$bridge_a" "$sta5" "$bridge_b"
```

Stop .38's association owner before the AP window ends, then use `guard stop`
on .39. Confirm the AP guard's `restored` marker and both separate CSA restore
receipts. Read back both original channels, the 5 GHz CAC-complete state,
stock associations, two-way Ethernet management and the original 6 GHz
service. This stage qualifies the two upstream paths. A parent handoff
requires additional downstream BSSs, an authenticated leaf and controller
reconciliation.

The disposable OpenWrt checks use a real bridge, two child links and a
veth-backed endpoint per subnet. The station control replies and CSA state
are fixtures. `guest.sh GUARD HOLDER split` covers a stock-client arrival and
loss of the primary watcher. `guest-peer-check.sh GUARD` exercises reverse
ICMP and rejects swapped bridge-source identities.

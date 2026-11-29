# Root MLO AP lifecycle candidate

`internal/mloap` replaces the fixed 1+3 trial config template with an
explicit profile of currently owned MLD link VIFs. It renders a private
hostapd config per link, with one consistent MLD address and sorted link
IDs/MACs. The renderer supports the T2 pilot's 5 GHz 80 MHz and 6 GHz 160 MHz
profiles, plus opt-in 6 GHz 320 MHz syntax; it does not select a channel or
claim regulatory eligibility. The caller must compare each requested link to
actual radio capability, current width, BSSID and VIF ownership.

The trial transaction requires a **detached router-local rollback guard**
before the first hostapd BSS ADD. It verifies the owned VIFs and working
fallback before and after each ADD. On any failure it removes every attempted
BSS in reverse link-ID order, including a partial ADD. It disarms the guard
and deletes staged private configs only after all BSSes are absent and the
fallback forwards. Failed cleanup leaves the guard armed and returns a retry
handle. It never deletes or downs an MLD parent or link VIF.

Linux/QSDK `LinuxOps` now binds a root-owned, boot-scoped manifest to exact
MLD/link VIF MACs, ifindices, phys, radios, bridge and observed channel/width.
It uses private staged configs and hostapd's global Unix datagram control
socket for BSS ADD/REMOVE, then verifies the per-BSS STATUS identity. Its
detached local shell guard retries reverse-order BSS removal after a bounded
deadline; each removal rechecks the boot and VIF ownership, and it never
deletes a VIF. `ProvisionOwnerManifest` atomically installs a creation receipt
only after exact readback of the boot, MLD/link ifindices, addresses, phys,
bridge and channels; it refuses to replace an existing manifest. The caller
must supply the receipt from controlled VIF creation. `FallbackProbe` can
verify a specified stock AP BSSID/frequency plus a bound bridge source IP,
route to a named peer, and sourced ICMP reply. The caller must select a peer
on the independent fallback path. The adapter is opt-in and is not wired into
the daemon or a live trial command.

The live T2 cross-band attempt has not proved that the 5 GHz MLO BSS can
coexist with the stock AP, that the relay discovers and joins both links, or
that the 6595 MHz link beacons. Earlier work proved only the 5955 MHz link-3
beacon and safe short BSS coexistence. A successful two-link forwarding
baseline is required before any one-link fault trial. The Linux fake-sysfs
and fake-socket tests establish transaction behavior, not RF compatibility.

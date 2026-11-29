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

There is deliberately no production `Ops` implementation yet. The live T2
cross-band attempt has not proved that the 5 GHz MLO BSS can coexist with the
stock AP, that the relay discovers and joins both links, or that the 6595 MHz
link beacons. Earlier work proved only the 5955 MHz link-3 beacon and safe
short BSS coexistence. A field `Ops` adapter must bind the exact active boot,
netdev ifindices, parent phy, hostapd control sockets, config hashes, bridge
ownership and fallback traffic to the guard; `StagePrivate` and `ArmRollback`
must be atomic on failure, and `RemoveBSS` must be safe to retry. A successful
two-link forwarding baseline is required before any one-link fault trial.

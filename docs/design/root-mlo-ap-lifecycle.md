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

`wmeshd root-ap mlo-preflight -spec PATH` is a read-only CLI gate. `PATH` must
be root-owned and mode 0600 JSON with `manifest_path`, `sae_file`, `profile`
and `fallback`. The profile and fallback use the fields of Go's `Profile` and
`FallbackProbe` types; their MACs are six-byte JSON arrays. It requires an
installed creation receipt, exact current channel, width and center
frequency on each owned VIF, the same QSDK `mldphy_name` for all radios,
explicit EHT AP capability in `iw phy ... info`, a working independent
fallback, and absent MLO BSS sockets. Missing evidence fails closed. The
current VIF creation path does not emit a controlled receipt, so this CLI
does not provision VIFs or offer a live `ADD` command yet.
Even if the local check passes, it reports `mlo_preflight=local_ready` with
`independent_host_management=unverified`: the router cannot prove how the
operator's SSH path reaches it. The
[host route audit](../validation/t2-mlo-management-route-audit-2026-11-29.md)
currently rejects both management IPs and the apparent Ethernet forward as
tunnel-routed. A route candidate would still need an outage-survival proof
before AP/VIF mutation.

Retained T2 MLD VIFs without a creation receipt do not qualify for a silent
owner manifest based on sysfs alone. An explicit guarded adoption could be
safe only if a same-boot root-created record from the original VIF creation
transaction binds each ifindex, MAC, phy, radio, MLD parent, bridge and
creation intent, and the adoption step rechecks that record, the live state,
the independent fallback and absent BSSes before writing a no-replace owner
marker. The existing fixed shell guard's `owner` text lacks ifindices and a
full creation receipt, so it cannot establish this proof. This candidate
therefore leaves retained VIFs untouched; a controlled fresh creation path
that emits the receipt is needed for a positive preflight.

`PlanVIFProvision` now inventories the requested MLD parent and links without
creating or deleting them. It checks EHT AP evidence in the frequency's own
`iw phy` band block, not anywhere on a multiband phy. It reports retained VIFs
as blockers. Even if all names are absent, it reports the missing qualified
AP MLD-parent creator: the repository proves QSDK `iw ... type __ap mld_iface`
for a **link** under a parent, but does not prove an AP parent creation command
or a receipt hook. The concrete readiness path is to add a same-boot receipt
hook to the platform's controlled AP MLD-parent and link VIF creator, then
invoke `ProvisionOwnerManifest` with those creation results and rerun
`mlo-preflight`. On the current T2, first choose a maintenance window in
which the platform can recreate the retained parent and links through that
controlled path while an independent management and fallback route remains
available. This code does not reload Wi-Fi or remove the retained VIFs.

The provision plan also blocks a reversible VIF transaction on T2 because
the [cross-band root AP trial](../validation/t2-crossband-root-ap-2026-11-28.md)
records a QSDK reboot during MLD netdev deletion. Its guard intentionally
retained a newly created `wmml1` after rollback. The later
[rearm analysis](../validation/t2-crossband-rearm-offline-analysis-2026-11-28.md)
also records an overlay management outage during combined VIF creation,
bridge attachment and BSS activation; it could not isolate the cause.
`backhaul.MLO.Teardown` deletes **station** links, which is not proof that AP
MLD link deletion is safe. A production AP/VIF transaction requires a
same-boot controlled creation receipt, a verified AP MLD-parent creator,
demonstrated safe AP-link deletion/rollback on the target QSDK build, and an
independent management route with a local guard. Until then, the default and
opt-in code both refuse AP VIF provisioning; the BSS-only transaction remains
separate and cannot establish one-link survivor by itself.

The live T2 cross-band attempt has not proved that the 5 GHz MLO BSS can
coexist with the stock AP, that the relay discovers and joins both links, or
that the 6595 MHz link beacons. Earlier work proved only the 5955 MHz link-3
beacon and safe short BSS coexistence. A successful two-link forwarding
baseline is required before any one-link fault trial. The Linux fake-sysfs
and fake-socket tests establish transaction behavior, not RF compatibility.

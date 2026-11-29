# Retained MLD interfaces for a BSS-only trial

The root T2 currently retains `wmmld0`, `wmml1`, and `wmml3` from earlier
trials. Its two link BSSes were enabled together in one guarded pilot while
the independent 6595 MHz fallback carried 300/300 100 ms probes. Those
interfaces lack a same-boot creation receipt and **cannot** be treated as
owned netdevs or deleted by the MLO AP controller.

`mloap.AcquireRetainedBSSLease` is a separate read-only path for using such
interfaces in a BSS-only trial. It requires a valid dynamic profile, a live
independent fallback verifier, the MLD parent already attached to the
expected bridge, no active trial BSS socket, and exact current-boot readback
of each interface's ifindex, MAC, radio PHY, MLD membership, AP type, down
flag, channel, width, center frequency, and EHT AP capability. It snapshots
those values in a
root-owned 0600 manifest with `scope=retained_bss_only`; existing manifests
are never replaced. `ProvisionOwnerManifest` refuses that scope as a creation
receipt. The existing `mloap.Trial` guard removes only hostapd BSSes and
never deletes or downs a netdev.

The lease does not attach the parent bridge, create a link, start hostapd,
or prove QSDK AP/STA coexistence. A separate router-local guard must own the
bridge attach and restore before a BSS trial can acquire the lease. The
existing `root-ap mlo-preflight` also requires private SAE material, exact
fallback on a disjoint radio, and independent management evidence. The
retained lease must be discarded after this boot; a changed ifindex, MAC,
PHY, channel or bridge makes subsequent `VerifyOwned` fail closed.

This closes a software ownership/readback gap for the **root BSS-only** step.
It does not enable relay MLO association, two-link forwarding, a one-link
survivor, or a production VIF provisioner. The QSDK MLD-parent creation and
safe deletion path remains unqualified; `PlanVIFProvision` continues to
reject a new provisioning transaction without those platform operations.

Verification: `go test ./internal/mloap -count=1` passed on macOS and in a
root Linux container. Fault tests reject changed netdev identity, MLD-phy
membership, active BSS, missing EHT capability, broken fallback, and use of
the retained lease as a creation receipt. No router was changed.

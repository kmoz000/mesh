# Routed-client two-node transaction gate

The opt-in transaction code in `internal/routedclient` now joins the authenticated v3 controller claim ledger, agent Prepare/Commit/Withdraw outcomes, and durable local route/firewall ownership. The installed daemon still leaves this path disabled. These tests are software qualification, not a physical client or roaming result.

## Required runtime wiring

1. Supply a relay proof collector that reads the actual client gateway address/interface, scoped dnsmasq DHCP authority and lease generation, duplicate lease inventory, exact associated parent BSSID/backhaul IP, forwarding and firewall policy. Publish its bounded cached `ClientRoute` through `RelayReportCache`; call `Refresh` off the packet loop before Reports. A missing readback produces no claim.
2. Supply an independent root collector for root DHCP exclusion, exact parent peer, root forwarding, and absence of a foreign return route. It must read the kernel and DHCP authority directly, not copy the relay Report. Build the full `Evidence` from current observations; neither desired UCI nor an earlier successful tick qualifies.
3. Install an independent, process-external rollback watchdog on **each** node. Its `Arm`/`Renew` operation must persist the exact owner tag, object identities and expiration before mutation; expiry removes only those objects, with readback. A Go timer inside `wmeshd` does not satisfy this interface.
4. Add a source-bound bidirectional traffic probe for an actual client address and root-side endpoint. It must verify both directions and distinguish a physical station from a synthetic namespace client. Keep the packet handler's `Queue` bounded and nonblocking; run the worker and periodic monitors outside it.
5. Configure a root-owned durable claim ledger and separate root/relay durable route intents, then enable v3 route directives explicitly. On either daemon restart, withdraw prior owned objects before accepting new work. Do not enable this feature if any component above is absent.

The current authenticated directive lease is at most 30 seconds. The local worker and coordinator withdraw at its deadline even if proof remains good. A continuous service needs a separately specified authenticated lease-renewal protocol; repeated local watchdog renewals alone cannot extend authority.

## Live hardware qualification sequence

Use the two T2s with relay management retained on `192.168.200.2`, a distinct, verified relay client prefix (the previous disposable `192.168.201.0/24` experiment is an example), and disjoint root/relay DHCP authority. Preflight both boot IDs, exact interfaces and peers, DHCP pools/leases, root route ownership, firewall chain order, radio association, and packet loss/latency. Capture raw output and hashes. Keep LAN UCI, radio settings and installed daemon untouched during the disposable trial.

Arm independent router-local watchdogs and record their cleanup commands and deadlines. Start root and relay transaction workers; verify restart cleanup with an injected orphan intent. Issue authenticated Prepare and require the relay's exact owned outbound/inbound rule readbacks. Require an independently verified root return route before Commit. Connect a **physical Wi-Fi client** to the relay client SSID, obtain a lease in the distinct prefix, and run client-to-root and root-to-client source-bound ICMP/TCP/UDP probes. Record packet counts, loss, latency distribution and throughput against a direct-path baseline. A synthetic veth client can debug routing but does not qualify Wi-Fi client forwarding.

Inject one failure at a time: DHCP authority loss, duplicate lease, parent BSSID change, backhaul IP change, root route replacement, relay firewall rule removal, controller loss, daemon kill and watchdog expiry. Each case must withdraw only tagged objects, preserve management/radio access, clear both intents, and show absent kernel objects in a later independent readback. Reboot each daemon separately and repeat. Do not mark the path stable until physical-client and all rollback cases pass on the release build.

## Limits

This routed fallback provides L3 connectivity for a distinct relay client prefix over a three-address backhaul. It does not provide a common L2 broadcast domain, preserve an IP address across node roaming, prove fast roam, or replace four-address/MLO capability where those modes work. No Wi-Fi generation, radio count, channel width or static throughput target is hardcoded into the planner; acceptance follows observed forwarding and DHCP capabilities. The earlier live T2 synthetic trial proved scoped traffic through a temporary network namespace only; it did not qualify a physical client or this production runtime wiring.

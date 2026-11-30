# Disposable hwsim service-host fallback and return

The guest used two OWE MLD links, a separate SAE standby, a service host at `198.18.87.1:8080`, and an unrelated management default via `mg-sta`. All namespaces and hwsim interfaces were removed afterward. This is a simulator result, not a T2 hardware result.

## Fallback

The `up-host`/`run-host` fixture and cameshd `044ae573534f2064d4b9746bd6f279f171473dcd3f8879ba87a93ebde8c33de1` established source-bound MLD service before disabling the AP's carrying link. After three failed primary checks, cameshd moved only the dedicated address/host route to the SAE standby. Its log recorded baseline at 11:41:46.099 UTC, primary failure at 11:41:50.118, address/route movement at 11:41:50.546, and independent standby service at 11:41:50.623. The 50 ms source-bound probe had 43 good replies before the fault, 47 consecutive misses, then 209 good replies. Management default remained via `mg-sta`; source-bound management ping was 3/3. Raw logs are in [raw.tgz](evidence/hwsim-service-host-fallback/raw.tgz).

## Normal agent return attempt

The normal agent used the final ARM64 binary `c39880d588572cdc0d0bdb712b059eec1969590813ebbe58d22b75dffd52395d` and a separate primary probe source `198.18.80.2`, table 211, while the service stayed on standby. The AP link was enabled at guest uptime 8937.13. Three independent primary service checks failed at 11:46:18.589, 30.680, and 42.768 UTC. The agent did not promote the route; fallback and management remained healthy. `iw` reported both links valid and active, which did not prove forwarding. The return script had checked the `.80.2` route but had not established source-bound TCP service before the fault, so this first failure alone did not isolate the cause. Full receipt is [return-raw.tgz](evidence/hwsim-service-host-fallback/return-raw.tgz).

## Targeted path diagnostic

Before a new fault, `198.18.80.2` source-bound TCP returned `HTTP/1.0 200 OK`, source-bound ICMP was 3/3, and the AP bridge resolved `.80.2` to the MLD station MAC. An attempted standalone fallback with the older `e9e0a92d` binary refused the added table-211 route as potentially depending on the moved address. The later final binary includes the ownership fix. This aborted attempt did not move the service route.

After the test AP link was re-enabled, the station still reported `COMPLETED` and both link BSSIDs, but AP `iw station dump` and hostapd `all_sta` showed no station. A fresh `.80.2` source-bound TCP dial timed out, station neighbor `.80.1` was `INCOMPLETE`, and a scoped AP bridge capture saw zero ARP/TCP packets during the dial. The independent primary path had no forwarding, so the agent's refusal to move the service route was appropriate. The exact reauthorization prerequisite and whether a supplicant reassociation would restore it remain untested. Diagnostic headers, route, status and boot/time anchor are in [return-diagnostic.tgz](evidence/hwsim-service-host-fallback/return-diagnostic.tgz). No route was forced back.

The diagnostic guest was cleaned before the proposed manual `REASSOCIATE` follow-up arrived. A new disposable guest was then prepared for the scoped comparisons below; no physical radio was used.

## Scoped supplicant repair comparisons

A later clean guest used cameshd `235419626005f56f921ef5d88b0e4c8897943c1c9f124782b498866f564cf36b` for both standalone fallback and normal-agent return. Before the fault, the independent `.80.2` source returned HTTP 200, and STATUS showed a single wildcard OWE/PMF2 network, Wi-Fi generation 7, `id=0`, SSID `sim-mlo`, and AP MLD address `02:00:00:00:00:00`. The standalone fallback passed while the independent table-211 route remained present.

After the AP member was enabled, one `wpa_cli ... reassociate` returned `OK`. The AP reauthorized station MAC `02:00:00:00:01:00`, `.80.2` TCP returned HTTP 200, and the normal agent independently returned the dedicated `.87.1/32` route to `mld0`. The action was at guest uptime 9508.22, independent primary TCP succeeded at 9509.27, and agent return was logged at 9510.85. Standby source-bound 50 ms probes were 700/700 during repair; management ping was 3/3. The raw receipt is [reassoc-manual.tgz](evidence/hwsim-service-host-fallback/reassoc-manual.tgz).

In a separate clean guest, the same fault and fallback were repeated. The still-associated MLD exposed link 0 BSSID `02:00:00:31:81:61` at 2412 MHz in `iw link`, and the supplicant BSS cache matched that BSSID, SSID, frequency and OWE flags. One directed `wpa_cli ... roam 02:00:00:31:81:61` returned `OK` after AP member ENABLE at uptime 9797.54. Independent `.80.2` TCP returned HTTP 200 at 9800.73; the normal agent automatically returned the route at 9801.36. AP station dump changed from empty before the action to the reauthorized station MAC afterward. Standby probe was 700/700; management ping was 3/3. The route was never manually moved. Raw receipt: [roam-directed.tgz](evidence/hwsim-service-host-fallback/roam-directed.tgz).

An exact static BSSID pin was separately tested before MLD baseline. Pinning the sole supplicant profile to either the AP MLD address or either affiliated link BSSID left it scanning or transiently associated without service. That guest was cleaned; [pin-no-go.tgz](evidence/hwsim-service-host-fallback/pin-no-go.tgz) retains the final status. These manual repair results do not yet qualify an automatic normal-agent repair; that requires a fresh run without a caller-issued supplicant command.

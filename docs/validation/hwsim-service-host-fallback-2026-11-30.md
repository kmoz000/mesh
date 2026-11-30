# Disposable hwsim service-host fallback and return

The guest used two OWE MLD links, a separate SAE standby, a service host at `198.18.87.1:8080`, and an unrelated management default via `mg-sta`. All namespaces and hwsim interfaces were removed afterward. This is a simulator result, not a T2 hardware result.

## Fallback

The `up-host`/`run-host` fixture and cameshd `044ae573534f2064d4b9746bd6f279f171473dcd3f8879ba87a93ebde8c33de1` established source-bound MLD service before disabling the AP's carrying link. After three failed primary checks, cameshd moved only the dedicated address/host route to the SAE standby. Its log recorded baseline at 11:41:46.099 UTC, primary failure at 11:41:50.118, address/route movement at 11:41:50.546, and independent standby service at 11:41:50.623. The 50 ms source-bound probe had 43 good replies before the fault, 47 consecutive misses, then 209 good replies. Management default remained via `mg-sta`; source-bound management ping was 3/3. Raw logs are in [raw.tgz](evidence/hwsim-service-host-fallback/raw.tgz).

## Normal agent return attempt

The normal agent used the final ARM64 binary `c39880d588572cdc0d0bdb712b059eec1969590813ebbe58d22b75dffd52395d` and a separate primary probe source `198.18.80.2`, table 211, while the service stayed on standby. The AP link was enabled at guest uptime 8937.13. Three independent primary service checks failed at 11:46:18.589, 30.680, and 42.768 UTC. The agent did not promote the route; fallback and management remained healthy. `iw` reported both links valid and active, which did not prove forwarding. The return script had checked the `.80.2` route but had not established source-bound TCP service before the fault, so this first failure alone did not isolate the cause. Full receipt is [return-raw.tgz](evidence/hwsim-service-host-fallback/return-raw.tgz).

## Targeted path diagnostic

Before a new fault, `198.18.80.2` source-bound TCP returned `HTTP/1.0 200 OK`, source-bound ICMP was 3/3, and the AP bridge resolved `.80.2` to the MLD station MAC. An attempted standalone fallback with the older `e9e0a92d` binary refused the added table-211 route as potentially depending on the moved address. The later final binary includes the ownership fix. This aborted attempt did not move the service route.

After the test AP link was re-enabled, the station still reported `COMPLETED` and both link BSSIDs, but AP `iw station dump` and hostapd `all_sta` showed no station. A fresh `.80.2` source-bound TCP dial timed out, station neighbor `.80.1` was `INCOMPLETE`, and a scoped AP bridge capture saw zero ARP/TCP packets during the dial. The independent primary path had no forwarding, so the agent's refusal to move the service route was appropriate. The exact reauthorization prerequisite and whether a supplicant reassociation would restore it remain untested. Diagnostic headers, route, status and boot/time anchor are in [return-diagnostic.tgz](evidence/hwsim-service-host-fallback/return-diagnostic.tgz). No route was forced back.

The diagnostic guest was cleaned before the proposed manual `REASSOCIATE` follow-up arrived. No further guest or physical radio trial was run.

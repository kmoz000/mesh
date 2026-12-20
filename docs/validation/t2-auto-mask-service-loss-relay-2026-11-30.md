# Scoped service-loss trigger for the root auto-mask trial

For the root `.38` software auto-mask trial, relay `.39` temporarily provided an accept-and-close TCP endpoint bound only to `10.98.98.2:5206` on the existing 6595 MHz/160 MHz backhaul. A single temporary INPUT rule admitted TCP only from `10.98.98.1` on `wmbhsta0` to that port. The endpoint had a 160-second self-expiry and independent 180-second router-local rule/process cleanup. No relay receive queue, radio, route, production service or persistent firewall setting was changed.

The endpoint received 440 matching INPUT packets (23,760 bytes) before the parent-directed service-loss action. Its guard stopped at relay uptime **333282.25–333282.27**, removed the LISTEN socket and exact rule, and wrote a restoration receipt. The subsequent [relay proof](evidence/t2-backhaul6-auto-mask-service-relay-2026-11-30/) shows the endpoint and rule absent, boot unchanged, route to `.1` still on `wmbhsta0`, channel still 6595 MHz/160 MHz, and source-bound fallback ping 1/1 at 3.008 ms. The private stage and executable were removed after evidence capture.

This is an intentionally controlled application-service loss, not RF link loss. The root's separate trial must establish any auto-mask response or rollback from its own readbacks and timeline.

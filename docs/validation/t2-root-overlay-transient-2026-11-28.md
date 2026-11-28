# Transient root overlay management loss — 28 November 2026 UTC

At approximately 20:49 UTC, host ICMP and SSH to root overlay address
`10.255.255.38` stopped responding while relay overlay `10.255.255.39`
remained reachable. The observation followed an interrupted read-only root
`athstats`/`iw survey dump` query. The exact onset and cause are unknown; this
record does not attribute the outage to that command or to wmeshd.

Root was reachable by SSH to `192.168.24.250` through the existing host
port-22052 forward, which itself traverses the relay overlay. Root's boot,
`wmeshd` PID 6404, `eth0` address, default route, and `wantastic0` interface
were present. Relay-to-root backhaul ICMP returned 3/3. The validated
source-bound probe on relay, with binary SHA-256
`a79fa6d11ef9a55312271395146cfe2d51bf7bbd1461e7448e9bfc5cb81b81fb`,
then sent 200 requests at 100 ms starting 20:52:00.357 UTC from
`10.98.98.2` to `10.98.98.1`. It received **200/200**, with
`timing_valid=true`, zero scheduler misses and zero late replies. The
[compressed raw trace](evidence/root-overlay-loss/c22-relay-to-root-after-overlay-loss.json.gz)
has SHA-256 `c735221ef317912b2de954c9007be68886334190c72ec16af0d3d2edf1a45170`;
its decompressed JSON has SHA-256
`0583e386a9503797caf8186aa50c9b1a153bbbf9ad83c886cf4fc325852c0558`.

By 20:53:19 UTC, host `fping` again received 3/3 from both overlay addresses,
without a deliberate router restart or configuration change. This is a
management-path availability observation, not an MLO fault or failover trial.
It reinforces the need for independently reachable host console or Ethernet
management before disruptive radio qualification.

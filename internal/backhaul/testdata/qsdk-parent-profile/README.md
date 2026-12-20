# Unpinned station on the T2

On 30 November 2026 the standalone read-only test exercised the parent profile reader in commit `3efb614c` on the relay. Network 0 stayed associated to the same AP before and after the query. The controller still requires independent ownership and path evidence before issuing a trial.

```text
profile_id=0 current_ap=02:03:7f:12:dd:df akm=SAE pmf=2 bssid_policy=any direct_bssid_query=FAIL
PASS
```

The test executable had SHA-256 `b274b1b3af3f3ca89f95af748baaca9525222b49a23e3ee2b1c0e63803dc73b1`. Its source accompanies this receipt. It reads the association and the profile’s SSID, authentication mode, PMF policy, and BSSID policy. The T2 continued running its installed daemon.

To reproduce, use a Go build overlay that maps the absolute path `internal/backhaul/live_probe_linux_test.go` to this directory’s test source. Cross-build the test with `GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go test -overlay overlay.json -trimpath -ldflags='-s -w' -c -o profile-readback.test ./internal/backhaul`. On a T2 with this profile, run `CAMESHD_PROBE_IFACE=wmbhsta0 ./profile-readback.test -test.run '^TestT2CurrentProfileReadOnly$' -test.v`.

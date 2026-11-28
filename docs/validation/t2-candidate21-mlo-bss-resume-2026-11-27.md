# Candidate21 guarded MLO BSS-only diagnostic

Root T2 `G1TK7EY000506` ran candidate21 daemon SHA-256
`699a033b2d48ae82d8534aa7fa271318a1b410e9e7643211c624935eaa86c73c`;
relay T2 `G1TK7EY00023A` retained candidate20. Independent Ethernet SSH,
unchanged boot IDs, the original 6 GHz SAE station, and a root-to-relay
3/3 backhaul probe were checked before the trial. The existing root MLD
netdev owner, two saved hostapd configs, SAE file, modes, and hashes matched
the one-shot BSS-only guard's exact preconditions. The guard creates or
removes no netdevs.

At 23:29:43 UTC on 27 November 2026, the root-local 180-second watchdog was
armed before hostapd BSS changes. Both retained AP BSSes, `wmml2` at 6595 MHz
and `wmml3` at 5955 MHz, were enabled by 23:29:44. Root kernel messages
reported both as TX VAPs and two MLO links. Their saved configurations used
SSID `wmesh-mlo`, MLD link IDs 2 and 3, and matching MLD MACs. A router-local
100 ms source-bound probe on the original 6 GHz path received **1200/1200**
replies over 120 seconds, with no unanswered interval. This proves the
original fallback remained usable during the BSS window.

At 23:31:12 the relay MLD interface `wmbhmld0` was **not connected**; status
reported `selected_path=single` and zero active MLO links. The MLD supplicant
control socket was absent, root `all_sta` showed no MLO station, and both root
MLO link data counters were zero. Thus enabled AP BSSes did not produce a
two-link station baseline. No survivor fault was attempted.

The root watchdog removed both experimental BSSes at 23:32:42–43. A later
independent read-only check confirmed the active marker was clear, BSS control
sockets absent, retained netdevs DOWN, both boot IDs unchanged, root
candidate21 binary intact, relay MLD disconnected, relay single-link station
connected, and original 6 GHz traffic at 3/3. The probe JSON and phase log
are under `build/t2-candidate21-mloresume/` locally; compressed traces and
phase logs are in [the review evidence](evidence/candidate21-mloresume/).

The next diagnostic is to capture **fresh relay scan results while these
BSSes are enabled**, including the `wmesh-mlo` BSS timestamp and MLO IE. The
relay manager also refuses to tear down the live platform-adopted 6595 MHz
station because it does not own that interface; this check occurs before the
fresh-scan gate. The scan result therefore does not explain why automatic
promotion was not attempted in this configuration. A disjoint 5 GHz fallback could keep service up while a separate guarded
transition releases the adopted 6 GHz station; configuring the 5 GHz radio
alone does not free the occupied MLO radio. Keep AP-link fault
entry points disabled until both station links report connected, nonzero
frequencies and simultaneous positive data-packet deltas.

## Fresh scan diagnostic, 28 November 2026

A second one-shot BSS-only guard used a fresh v2 run directory and the same
retained, hash-checked netdevs and configurations. Root AP BSSes were enabled
at 17:19:54 UTC; root hostapd confirmed `wmml2` `ENABLED` at 6595 MHz with
BSSID `02:03:7f:12:dd:d0`, and `wmml3` `ENABLED` at 5955 MHz with BSSID
`02:03:7f:12:43:44`. One bounded relay supplicant scan was requested on the
working 6 GHz station with `SCAN freq=6595,5955`, and returned `OK`. Four
seconds later, and again during the BSS window, `SCAN_RESULTS` contained
only these entries:

```text
bssid / frequency / signal level / flags / ssid
02:03:7f:12:dd:df  6595  -38  [WPA2-SAE-CCMP][SAE-H2E][ESS]  wmesh-bh
02:03:7f:12:dd:de  6595  -38  [WPA2-EAP-SHA256-CCMP-256+GCMP-256+CCMP+GCMP][ESS]  wmesh-bh
02:03:7f:12:dd:dd  6595  -38  [WPA2-EAP-SHA256-CCMP][ESS]  9c99ea17ef6f233bf515953c811d555b
```

No `wmesh-mlo` row or BSS detail for `02:03:7f:12:dd:d0` appeared. The
relay single station stayed `COMPLETED`, its MLD remained disconnected, and
the Ethernet default route stayed in place. The BSSes were explicitly
removed at 17:20:34, forty seconds after enable, well before the 180-second
watchdog. The guard's active marker cleared, retained netdev ownership
remained valid, the root boot ID was unchanged, and the original 6 GHz path
replied to 3/3 post-stop pings. The overlapping 100 ms probe received
**1000/1000** replies over 100 seconds, including the AP start, scan, and
stop. Its raw JSON is `build/t2-candidate21-mloresume/root-radio-scan-100ms.json`
(SHA-256 `5e69f5aab8e4baf5e2613f4834b43015d4605b9b25814f0c2aeb74f6b519ad37`);
the root phase log SHA-256 is
`9ffee11acd11e55c0a9b794d8196bf083822746177ec32d0303744f3da61afbd`.

This directly supports a **QSDK scan visibility problem** in the relay's
working station view. It does not yet distinguish absent over-the-air
beacons from firmware/supplicant filtering of MLO or MBSSID profiles. The
platform-adopted station ownership gate is an independent, earlier blocker to
automatic promotion. A passive 5955 MHz capture subsequently confirmed root
MLO link 3 beacons; 6595 MHz visibility remains unproved. Do not force MLO
association until the fallback path is independently measured.

# Target procd delayed-registration fault trial (plan only)

This is a separate **dummy-service** trial on the T2 firmware. It does not
install `cameshd`, restart `wmeshd`, alter a radio or change routing. The
current helper's ten-second fence can observe a late procd registration
inside that window, but a Linux fault lab made it return success at 10.03 s
before a fake registration arrived at 11.2 s. Live candidate rollout stays
disabled until target procd ordering or an executable/registration fence
closes that cut.

## Preflight and ownership

Run relay first and root only after complete relay cleanup. Before any
dummy-service mutation, record boot ID, `df -k /tmp`, `ubus call service list
'{"name":"wmeshd","verbose":true}'`, exact `wmeshd` PID and
`/proc/<pid>/exe`, `pidof cameshd`, both source-bound radio probes and overlay
SSH. Require one healthy old `wmeshd` instance, no `cameshd`, no active
`cameshd` guard, and no service named `wmesh-guard-lab`. The target `ubus`
readback has one `wmeshd.instances.instance1`; `command` is a string array
(12 root or 14 relay entries), `env` and `respawn` are objects. Never print
environment values or credentials in the trial bundle.

Use a unique random token and own only `/tmp/wmesh-guard-lab-$token` and the
procd service name `wmesh-guard-lab`. Build two tiny, static ARM64 programs
that sleep for a bounded interval and have distinct exact paths, e.g.
`/tmp/.../old` and `/tmp/.../new`. Stage a tmpfs-only `USE_PROCD=1` init
script with one instance whose command is the selected dummy program. Its
service name must be `wmesh-guard-lab`; no `/etc/init.d` file or production
UCI option is written. Hash all three staged files. If the exact dummy
service name or any owned path already exists, abort.

Before registration, arm an independent **45-second local cleanup timer**
using the target's `/usr/bin/nohup` with stdin/stdout/stderr redirected and
verify its PID from a second SSH session. The timer deletes only the dummy
procd service via `ubus call service delete '{"name":"wmesh-guard-lab"}'`,
waits for both dummy executables to disappear from `/proc`, and removes only
the token-owned tmpfs directory. On an ubus/delete failure it retries until
the deadline and leaves an error log; a reboot clears this tmpfs-only service
and files. No test is started unless this cleanup worker is alive.

## Fault sequence

1. Register the dummy `old` command through the target `/etc/rc.common`
   `USE_PROCD=1` path. Read back `service list` with `name=wmesh-guard-lab`,
   verify exactly one running `instance1`, exact `command[0]`, unique PID and
   `/proc/PID/exe=old`. Recheck production `wmeshd` and both traffic paths.
2. Add a **test-mode-only** service-name override to `cameshd-guard-exec`
   (allowlist exactly `wmesh-guard-lab`) so the same fence logic can inspect
   the dummy service. Production mode must continue to hardcode `wmeshd`.
   Use a token-owned state directory; no production guard marker is used.
3. In a separate detached local process, submit a dummy `service set` for
   `new` at 3 seconds while the ten-second fence runs. The fence must reject
   the changed command and retain its test marker. Reset the dummy service to
   `old`, then prove its actual PID/executable, not merely the script exit.
4. Repeat with the new registration scheduled at **11.2 seconds**. A fence
   that returns success at 10 seconds before `new` arrives **fails** the
   no-late-action gate. The completed solution must either establish a
   bounded, target-proven procd request ordering before disarm or keep a
   non-executable candidate-path fence/owned guard active until all queued
   actions are drained. Observe beyond two target respawn intervals (5 s
   each) and include an interrupted `delete`/`set` RPC cut.
5. For every phase, capture monotonic start, queued request, ubus reply,
   procd desired command, actual PID/exe, local cleanup timer state, and
   production `wmeshd` identity. A retry or delayed spawn that changes the
   dummy command after the guard says complete is an explicit failure.

Cleanup is complete only when `ubus service list` has no dummy name, neither
dummy executable has a live process, all token-owned tmpfs files are gone,
the local cleanup worker exits, production `wmeshd` retains its original
command/PID/exe, and both routers' management and radio probes pass. Preserve
fault results and cleanup readbacks even when the test fails. This dummy
trial narrows the procd uncertainty; it does not by itself qualify the
`cameshd` binary or the other hardware feature gates.

# T2 stock AP MLD recovery capability (read-only)

On 2026-11-30, the existing .38 and .39 T2 routers were inspected without changing AP, radio, or station state. The check addressed the opt-in hwsim AP supervisor's exact `DISABLE_MLD` / `ENABLE_MLD` recovery actuator and its Linux pidfd watchdog prerequisite.

| Check | .38 | .39 |
| --- | --- | --- |
| Boot ID | `f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35` | `ca6c9a17-1b59-4e82-9844-dee69d2c5a70` |
| Kernel | `5.4.213` | `5.4.213` |
| `/usr/sbin/hostapd` SHA-256 | `dd922542c496228b493d442501c99cef67d87aa81ed5cdb4e17c564e7d375082` | same |
| Exact control command strings | `REMOVE`, `UPDATE_BEACON`; no `DISABLE_MLD`, `ENABLE_MLD`, or `LINK_REMOVE` | same |

The command-string check was `strings /usr/sbin/hostapd | grep -E '^(ENABLE_MLD|DISABLE_MLD|LINK_REMOVE|UPDATE_BEACON|REMOVE|ADD)$' | sort -u` on both devices. The binary contains other MLD-related code, so this result concerns the **specific AP-wide reset control commands**, not general MLO support. No reset command was issued to any stock BSS. The installed `wlanconfig` exposes `mlnawds`, `t2lm_test_cmd`, and `epcs_test_cmd` strings, but none establishes an owned AP-wide MLD disable/enable equivalent with verified member identity and safe rollback. These commands were not invoked.

On .38 only, a temporary Go ARM64 program started its own `sleep 20` child, used `os.FindProcess` on that child, inspected its own process handles, called `pidfd_open` (syscall 434), killed the child through the returned Go process handle, and waited for it. The result was:

```
findprocess_pidfd=3:anon_inode:[pidfd] raw_pidfd_open_errno=0
handle_kill_error=<nil>
child_wait=signal: killed
```

The test binary SHA-256 was `136a0b06bc68baf1a572c6f00d5fbd23f700d108a92bebeea4c0a28b182f8074`. Its private `/tmp/ca-pidfd.EOajNa` stage was removed and independently checked absent. This directly verifies the pidfd mechanism on .38's running kernel and Go runtime; .39 was not separately exercised.

**Decision:** the current stock hostapd cannot run the hwsim supervisor's exact grouped reset path. A T2 implementation needs a documented QSDK control with equivalent AP MLD lifecycle semantics, or an owned disposable MLD AP supervisor whose exact member processes and BSSIDs can be stopped and restarted together after independently proving fallback forwarding and absence of foreign clients. That alternative requires a separate guarded hardware qualification; no private MLD BSS was created in this check. The pidfd prerequisite is satisfied on .38, but it does not supply the missing AP control.

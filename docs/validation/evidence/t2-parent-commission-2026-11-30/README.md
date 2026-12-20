# Commissioning one physical T2 station binding from live evidence

The released RC7 controller preflight accepted one temporary administrative binding assembled from independent management sessions. The test obtained network and node IDs from allowlisted UCI fields and checked them against each running daemon's public status. It used the relay's live managed-station address and the AP BSSID read from its authenticated association. A fresh root controller report named that same enrolled relay and its backhaul peer. The controller's own running `-agents` argument selected its enrollment store.

The relay reported an active single-link backhaul on `wmbhsta0`. Its supplicant reported SAE COMPLETED; its current network required PMF. The station netdev MAC and the kernel's associated BSSID agreed with supplicant. Root `wmbh0` reported that BSSID at the same frequency. Hostapd showed the exact station as authenticated, associated, authorized and MFP; the kernel independently marked that station authorized. Both ends' interface generations and identities matched a second read.

The root's supervisor had a root-owned 0700 runtime directory, a 0600 config, and a 0600 owner record matching the AP interface and sysfs PHY. The live hostapd socket and the config had the same second-resolution timestamp. The root had one matching live BSS. The root's temporary mapping directory was 0700 and the binding was 0600. The released RC7 `parent-capable root -admin-bindings` check returned zero using the running controller's enrollment file. The [allowlisted receipt](observations.json) omits the stable node and network identifiers.

The installed QSDK init script has no parent-mode handling, and the stock UCI parent mode and station binding settings are unset. Successfully constructing and validating this mapping therefore establishes commissioning inputs for this pair. Enabling automatic parent selection requires a capable daemon and init configuration; no parent-role change or alternative-parent trial was run.

## Commissioned root mapping

The new root validator accepted the learned relay identity on the live owned AP. The same enrolled NodeID paired with an unassociated station MAC failed with empty stdout. The emitted valid mapping passed the released RC7 parser. [Positive and negative checks](validator.json)

After a read-only host dry run returned the same mapping, the clean integrated validator at `0ea8d25` installed the authorized single relay entry at `/etc/wmeshd/admin-stations.json`. That path was absent beforehand. The root-owned parent directory was 0700 and the new regular file was 0600. The released RC7 parser accepted the installed file against the running controller's enrollment store.

Repeating the same host install preserved the file's inode, size, modification time and digest. Both routers retained their installed daemon PID, boot, management and default routes, wireless configuration and association. Other enrollment directory entries retained their metadata. The final host helper, which also validates each opened status file, repeated the dry run and idempotent install successfully. Temporary device stages were removed. The mapping is intentionally present on the root. Stock UCI, init scripts and daemon settings were left in place. [Installation and idempotence checks](install.json)

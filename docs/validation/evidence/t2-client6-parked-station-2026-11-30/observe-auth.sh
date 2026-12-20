#!/bin/sh
# Attach a bounded event subscriber to the existing AP. Only peer identifiers
# and selected event names, numeric status and reason cross the filter.
set -eu
{ printf 'ping\nlevel 1\n'; sleep 120; printf 'quit\n'; } |
    hostapd_cli -p /var/run/hostapd-wifi2 -i wmbh0 |
    awk '
        function emit(s, t) {
            getline t < "/proc/uptime"
            close("/proc/uptime")
            split(t, a, " ")
            print a[1], s
            fflush()
        }
        /PONG/ {emit("control-pong"); next}
        /^> OK/ {emit("monitor-level-ok"); next}
        {
            line=tolower($0)
            peer=""
            if (index(line, "06:03:7f:12:1b:1b")) peer="06:03:7f:12:1b:1b"
            else if (index(line, "00:03:7f:12:1b:1b")) peer="00:03:7f:12:1b:1b"
            if (!peer) next
            event="peer-event"
            if (match(line, /ap-sta-(disconnected|connected)|authentication (failed|rejected)|sae authentication|pairwise key handshake completed|deauthenticated|disassociated|associated|authenticated/))
                event=substr(line, RSTART, RLENGTH)
            meta=""
            if (match(line, /(status_code|status|reason)=[0-9]+/))
                meta=substr(line, RSTART, RLENGTH)
            emit(peer " " event " " meta)
        }
    '

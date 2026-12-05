#!/bin/sh /etc/rc.common
# SOURCE ONLY. Stage under /tmp; do not install or enable at boot.
START=99
STOP=01
USE_PROCD=1

start_service() {
    procd_open_instance instance1
    procd_set_param command /bin/sh /tmp/wmesh-dualflow-relay-stage/guard.sh watch relay
    procd_set_param respawn 1 1 5
    procd_set_param stdout 0
    procd_set_param stderr 1
    procd_close_instance
}

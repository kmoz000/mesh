#!/bin/sh /etc/rc.common
# Install as /etc/init.d/mlo-parent-bridge-restore and enable before trial.
START=05
STOP=05
start() {
    /usr/sbin/t2-mlo-parent-bridge-guard boot-restore
}

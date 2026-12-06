# Relay .51 rsyslog file-only storm filter, disposable VM only

At the parent-reported 07:25 read-only sample, `/tmp` free was 46,912 KiB,
below the existing 49,152 KiB abort floor. The installed mode-0664
`logrotate.conf` is ignored by the observed logrotate dry run. No target
config, repacd, rsyslog, logrotate, FIFO, or log inode is changed here.

This VM candidate tests only rule-order semantics. It derives from the
previous five-file/ompipe fixture. The pipe action runs first, then a
conditional **all.log action only** excludes captured-shape `procd:`
`/etc/rc.d/S97repacd:` messages and `repacd.init:` not-ready messages. The
kernel/authpriv/cron/local7 actions stay below it, without `stop`. Synthetic
Unix-socket frames use the separately measured bare `<PRI>procd: message`
and `<PRI>repacd.init: message` shape; a VM-only `parsed.log` sidecar records
exact `%syslogtag%`, `%programname%`, and `%msg%` and must match the intended
properties before any filter success. This sidecar is diagnostic and would
not be part of a target config.
Synthetic
storm messages must appear exactly once in the pipe capture and zero times
in `all.log`; unrelated procd/other lookalikes and normal user messages
must remain in `all.log`. Distinct kernel/authpriv/cron/local7 tags must
appear exactly once in their specialized outputs before and after HUP and
across two rsyslog process generations. Both file and pipe routing are
asserted before any positive marker.

Seven disposable cases: normal HUP; local caller killed before HUP; local
caller killed after HUP; unknown HUP result quarantined without replay;
near-full FIFO held through HUP, with any missing pipe delivery quarantined;
reader loss, which refuses HUP when rsyslog retains an O_RDWR pipe fd; and
terminate/start rsyslog with the same private config, checking both exact
process generations and post-restart routing. A failure must preserve raw
stage, rsyslog/reader terminal receipts, config-check output, and per-output
tag evidence. This is an Ubuntu disposable runner test with an unconfined
private rsyslogd copy, not the QSDK target binary or radio environment.

Even a VM pass would not make live filtering safe. The proposed predicate
intentionally removes some repacd diagnostics from the durable all.log,
though the pipe still receives them in the fixture. Real .51 ompipe was
observed O_RDWR, with unresolved near-full delivery; changing the config
requires a separately qualified service reload/restart and rollback. At
current free space the archive/cleanup floor fails. The next target step is
bounded read-only same-boot capacity, writer, config, repacd, and wired/mesh
health readback only; no live filter or rotation is authorized.

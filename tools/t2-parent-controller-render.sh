#!/bin/sh
# Compare the next boot's service to the currently registered T2 instance
# without registering a service or executing radio commands. The argument names
# a private stage containing the checksum-verified cameshd and packaged init.
set -e
umask 077
stage=${1:?private stage required}
case "$stage" in /tmp/*) ;; *) exit 2;; esac
case "$stage" in *[!A-Za-z0-9./_-]*|*/../*|*/..) exit 2;; esac
[ "$(stat -c '%u:%a' "$stage")" = 0:700 ] && [ ! -L "$stage" ] || exit 2
[ -f "$stage/init" ] && [ -x "$stage/cameshd" ] || exit 2
die() { echo "$1" >&2; exit 1; }

role=root
if [ "$#" -ne 1 ]; then
    [ "$#" -eq 5 ] && [ "$2" = relay ] || die invalid_render_arguments
    role=relay
    station=$3; root_ip=$4; source_ip=$5
    [ -n "$station" ] && [ -n "$root_ip" ] && [ -n "$source_ip" ] || die missing_path
fi
real_uci=$(sha256sum /etc/config/wmesh)
[ -z "$(uci changes wmesh)" ] || die pending_wmesh_changes
work=$(mktemp -d /tmp/ca-parent-render.XXXXXX)
trap 'rm -rf "$work"' EXIT
mkdir "$work/cfg" "$work/save"
cp /etc/config/wmesh "$work/cfg/wmesh"
draft() { uci -c "$work/cfg" -P "$work/save" "$@"; }
[ "$(draft get wmesh.global.role)" = "$role" ] || die wrong_role
draft set wmesh.global.daemon_bin=/usr/sbin/cameshd
draft set wmesh.global.parent_mode=capable
if [ "$role" = relay ]; then
    [ "$(draft -q get wmesh.global.backhaul_sta_if || echo wmbhsta0)" = "$station" ] || die configured_station_mismatch
    [ "$(draft -q get wmesh.global.backhaul_route_service || echo 0)" = 0 ] || die route_service_owns_path
    for opt in parent_source_ip parent_measure_ip parent_owner_marker; do
        [ -z "$(draft -q get "wmesh.global.$opt" || :)" ] || die explicit_trial_input
    done
    previous=$(draft -q get wmesh.global.parent_root_ip || :)
    [ -z "$previous" ] || [ "$previous" = "$root_ip" ] || die configured_root_conflict
    actual_source=$("$stage/cameshd" parent-capable source -station-if "$station" -root-ip "$root_ip") || die source_lookup_failed
    [ "$actual_source" = "$source_ip" ] || die source_lookup_differs
    draft set "wmesh.global.parent_root_ip=$root_ip"
fi
[ -z "$(draft -q get wmesh.global.qsdk_tdma_radios || :)" ] || die init_applies_radio_quota
[ "$(draft -q get wmesh.global.native_demand_enabled || echo 0)" = 0 ] || die unexpected_sidecar
for opt in parent_admin_station_bindings parent_station_bindings; do
    [ -z "$(draft -q get "wmesh.global.$opt" || :)" ] || die explicit_binding_path
done
# Some QSDK uci versions leave the delta uncommitted with -c and -P.
# Reopen an explicitly materialized file with an empty delta directory.
mkdir "$work/future" "$work/empty"
draft -S -n export wmesh > "$work/export"
[ "$(head -n 1 "$work/export")" = 'package wmesh' ] || die invalid_export
sed '1d' "$work/export" > "$work/future/wmesh"
future() { uci -c "$work/future" -P "$work/empty" "$@"; }
[ "$(future get wmesh.global.parent_mode)" = capable ] &&
    [ "$(future get wmesh.global.daemon_bin)" = /usr/sbin/cameshd ] || die future_config_not_committed
draft -S -n export wmesh > "$work/expected.export"
future -S -n export wmesh > "$work/actual.export"
cmp -s "$work/expected.export" "$work/actual.export" || die materialized_config_differs
future_config=$(sha256sum "$work/future/wmesh" | awk '{print $1}')
# Redirect only the executable pathname in the sandbox. No ubus service set,
# delete or reload function is available in this shell.
draft set "wmesh.global.daemon_bin=$work/dispatch"
cat >"$work/dispatch" <<'DISPATCH'
#!/bin/sh
if [ "$1" = parent-capable ] && [ "$2" = "$RENDER_ROLE" ]; then
    echo checked >> "$RENDER_WORK/preflights"
    exec "$RENDER_BINARY" "$@"
fi
echo refused > "$RENDER_WORK/unexpected"
exit 1
DISPATCH
chmod 700 "$work/dispatch"
# Load the shipped firmware's config accessors once. On older QSDK builds
# config_load can select the live package despite UCI_CONFIG_DIR. Feed those
# same accessors the explicitly exported, committed sandbox package.
sed -e "s|/usr/sbin/cameshd|$work/dispatch|g" -e 's@^[[:space:]]*\. /lib/functions.sh$@:@' "$stage/init" > "$work/init"
export RENDER_ROLE="$role" RENDER_WORK="$work" RENDER_BINARY="$stage/cameshd" UCI_CONFIG_DIR="$work/cfg"
procd_open_instance() { [ "$#" -eq 0 ] || die unexpected_instance; echo open >> "$work/instances"; }
procd_close_instance() { echo closed >> "$work/instances"; }
procd_set_param() {
    key=$1; shift
    case "$key" in
    command)
        [ "$1" = "$work/dispatch" ] || die unexpected_binary
        shift
        printf '%s\0' /usr/sbin/cameshd "$@" > "$work/actual.command"
        ;;
    env) printf '%s\n' "$@" > "$work/actual.env";;
    respawn) [ "$#" -eq 0 ] || die nondefault_respawn; echo default > "$work/respawn";;
    stdout|stderr) [ "$#" -eq 1 ] && [ "$1" = 1 ] || die changed_logging;;
    *) die unexpected_service_parameter;;
    esac
}
procd_append_param() {
    [ "$1" = env ] || die unexpected_service_append
    shift; printf '%s\n' "$@" >> "$work/actual.env"
}
(
    . /lib/functions.sh
    config_load() {
        [ "$1" = wmesh ] || die unexpected_config_package
        local DATA
        DATA=$(draft -S -n export wmesh) || die invalid_draft
        eval "$DATA"
        config_get render_mode global parent_mode
        config_get render_binary global daemon_bin
        [ "$render_mode" = capable ] && [ "$render_binary" = "$work/dispatch" ] || die invalid_draft_selection
    }
    . "$work/init"
    start_service
)
[ ! -e "$work/unexpected" ] && [ "$(cat "$work/preflights")" = checked ] || die preflight_failed
[ "$(cat "$work/instances")" = "$(printf 'open\nclosed')" ] && [ -f "$work/respawn" ] || die unexpected_service_count
. /usr/share/libubox/jshn.sh
record=$(ubus call service list '{"name":"wmeshd","verbose":true}')
json_load "$record"
json_select wmeshd && json_select instances || die missing_service
json_get_keys instances
set -f
set -- $instances
[ "$#" -eq 1 ] && [ "$1" = instance1 ] || die ambiguous_service
json_select instance1
json_get_var running running
[ "$running" = 1 ] || die controller_not_running
json_select command
json_get_keys args
for k in $args; do
    json_get_var arg "$k"
    if [ "$k" = 1 ]; then
        [ "$arg" = /usr/sbin/wmeshd ] || die unexpected_original_binary
        arg=/usr/sbin/cameshd
    fi
    printf '%s\0' "$arg"
done > "$work/expected.command"
if [ "$role" = root ]; then
    printf '%s\0' -protocol-v3-experimental -parent-admin-stations-file /etc/wmeshd/admin-stations.json -auto-parent-experimental -remote-parent-proof-experimental
else
    printf '%s\0' -protocol-v3-experimental -parent-trial-experimental -parent-trial-discovered-target-experimental -parent-trial-root-ip "$root_ip" -parent-trial-discover-source
fi >> "$work/expected.command"
cmp -s "$work/actual.command" "$work/expected.command" || die future_command_differs
json_select .. && json_select env || die missing_original_environment
json_get_keys keys
for key in $keys; do json_get_var value "$key"; printf '%s=%s\n' "$key" "$value"; done | LC_ALL=C sort > "$work/expected.env"
LC_ALL=C sort "$work/actual.env" > "$work/sorted.env"
if ! cmp -s "$work/expected.env" "$work/sorted.env"; then
    printf 'registered env names: ' >&2; cut -d= -f1 "$work/expected.env" | tr '\n' ' ' >&2; echo >&2
    printf 'rendered env names: ' >&2; cut -d= -f1 "$work/sorted.env" | tr '\n' ' ' >&2; echo >&2
    die future_environment_differs
fi
[ "$real_uci" = "$(sha256sum /etc/config/wmesh)" ] && [ -z "$(uci changes wmesh)" ] || die production_configuration_changed
printf 'future_command_verified=true\nfuture_environment_verified=true\n'
if [ "$role" = root ]; then
    echo private_mapping_preflight=passed
else
    printf 'relay_source_verified=true\nstation_ownership=runtime_check_required\n'
fi
printf 'future_config_sha256=%s\n' "$future_config"

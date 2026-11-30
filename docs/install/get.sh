#!/bin/sh
# WantasticMesh installer — https://aiwifimesh.wantastic.app
# Usage: curl -fsSL https://aiwifimesh.wantastic.app/install/get.sh | sh
#        sh get.sh --uninstall
#        sh get.sh --no-service
#        sh get.sh --help
set -eu

INSTALLER_VERSION="1.1.0"
BASE_URL="${WMESH_URL:-https://aiwifimesh.wantastic.app}"
RELEASE_URL="${WMESH_RELEASE_URL:-https://github.com/kmoz000/mesh/releases/latest/download}"
BIN_DST=/usr/bin/cameshd
CONF_DIR=/etc/wmesh
CONF_FILE="$CONF_DIR/wmesh.conf"

USE_COLOR=false
if [ "${TERM:-}" != "" ] && [ "${TERM:-}" != "dumb" ] && [ -t 1 ]; then USE_COLOR=true; fi
bold()  { $USE_COLOR && printf '\033[1m%s\033[0m' "$*" || printf '%s' "$*"; }
green() { $USE_COLOR && printf '\033[32m%s\033[0m' "$*" || printf '%s' "$*"; }
red()   { $USE_COLOR && printf '\033[31m%s\033[0m' "$*" || printf '%s' "$*"; }
warn()  { printf '%s\n' "$(red "warning:") $*" >&2; }
die()   { printf '%s\n' "$(red "error:") $*" >&2; exit 1; }
info()  { printf '  %s\n' "$*"; }
confirm() {
    [ -r /dev/tty ] || return 1
    printf '%s [y/N] ' "$1"
    read ans < /dev/tty || ans=""
    case "$ans" in y|Y|yes|YES) return 0 ;; *) return 1 ;; esac
}
dl() {
    if command -v curl >/dev/null 2>&1; then curl -fsSL "$1" -o "$2"
    elif command -v wget >/dev/null 2>&1; then wget -q -O "$2" "$1"
    elif command -v uclient-fetch >/dev/null 2>&1; then uclient-fetch -q -O "$2" "$1"
    else die "need curl, wget, or uclient-fetch"; fi
}
banner() {
    printf '\n'; info "$(bold 'WantasticMesh Installer') v$INSTALLER_VERSION"
    info "$BASE_URL"; printf '\n'
}
usage() {
    cat <<'EOF'
Usage: get.sh [OPTIONS]
  --help         Show this help
  --uninstall    Remove WantasticMesh from this device
  --no-service   Install binary and config only, skip service setup
Environment:
  WMESH_URL      Override base URL (default: https://aiwifimesh.wantastic.app)
  WMESH_RELEASE_URL  Override the release download directory
EOF
    exit 0
}

FLAG_UNINSTALL=false; FLAG_NO_SERVICE=false
for arg in "$@"; do
    case "$arg" in
        --help|-h) usage ;; --uninstall) FLAG_UNINSTALL=true ;;
        --no-service) FLAG_NO_SERVICE=true ;; *) die "unknown option: $arg" ;;
    esac
done

detect_platform() {
    OS=$(uname -s 2>/dev/null || echo Unknown)
    ARCH=$(uname -m 2>/dev/null || echo unknown)
    case "$OS" in Linux) ;; *) die "unsupported OS: $OS (requires Linux)" ;; esac
    IS_OPENWRT=false; IS_QSDK=false; HAS_SYSTEMD=false
    [ -f /etc/openwrt_release ] && IS_OPENWRT=true
    { [ -d /sys/module/qca_ol ] || [ -d /sys/module/qca_wifi ]; } && IS_QSDK=true
    command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ] && HAS_SYSTEMD=true
    [ "$ARCH" = "aarch64" ] || die "this installer requires aarch64; found $ARCH"
    if $IS_OPENWRT; then
        BIN_DST=/usr/sbin/cameshd
        CONF_FILE=/etc/config/wmesh
    fi
}
check_deps() {
    missing=""
    for cmd in hostapd iw ip; do
        command -v "$cmd" >/dev/null 2>&1 || missing="$missing $cmd"
    done
    if [ -n "$missing" ]; then
        warn "missing runtime dependencies:$missing"
        if $IS_OPENWRT; then info "install with: opkg update && opkg install$missing"
        elif command -v apt-get >/dev/null 2>&1; then info "install with: apt-get install$missing"
        elif command -v yum >/dev/null 2>&1; then info "install with: yum install$missing"
        fi
    fi
}
need_root() { [ "$(id -u)" -eq 0 ] || die "must be run as root (try: sudo sh get.sh)"; }

do_uninstall() {
    banner; info "Uninstalling WantasticMesh..."; printf '\n'
    ( : </dev/tty ) 2>/dev/null || die "uninstall requires an interactive terminal"
    if $IS_OPENWRT && [ -x /etc/init.d/wmeshd ] && confirm "Stop and remove OpenWrt service?"; then
        /etc/init.d/wmeshd stop 2>/dev/null || true
        /etc/init.d/wmeshd disable 2>/dev/null || true
        rm -f /etc/init.d/wmeshd; info "removed /etc/init.d/wmeshd"
        /etc/init.d/wmeshd-root-ap stop 2>/dev/null || true
        /etc/init.d/wmeshd-root-ap disable 2>/dev/null || true
        rm -f /etc/init.d/wmeshd-root-ap /usr/libexec/wmeshd-root-ap
    elif $HAS_SYSTEMD && [ -f /etc/systemd/system/wmeshd.service ] && confirm "Stop and remove systemd service?"; then
        systemctl stop wmeshd 2>/dev/null || true; systemctl disable wmeshd 2>/dev/null || true
        rm -f /etc/systemd/system/wmeshd.service; systemctl daemon-reload 2>/dev/null || true
        info "removed wmeshd.service"
    fi
    [ -f "$BIN_DST" ] && confirm "Remove $BIN_DST?" && rm -f "$BIN_DST" && info "removed $BIN_DST"
    [ -d "$CONF_DIR" ] && confirm "Remove $CONF_DIR/?" && rm -rf "$CONF_DIR" && info "removed $CONF_DIR/"
    [ -f "$CONF_FILE" ] && confirm "Remove $CONF_FILE?" && rm -f "$CONF_FILE" && info "removed $CONF_FILE"
    printf '\n'; info "$(green 'WantasticMesh uninstalled.')"; exit 0
}

download_archive() {
    TMP=$(mktemp -d /tmp/wmeshd-install.XXXXXX 2>/dev/null) || {
        TMP=/tmp/wmeshd-install.$$; mkdir -p "$TMP"; }
    trap 'rm -rf "$TMP"' EXIT INT TERM
    info "downloading cameshd ARM64 release..."
    dl "$RELEASE_URL/SHA256SUMS" "$TMP/SHA256SUMS" \
        || die "release SHA256SUMS is missing; refusing an unverified install"
    # Select from the authenticated manifest, never by a failed download. A
    # manifest that names a new archive must not silently fall back to old code.
    manifest_hash() {
        awk -v name="$1" '$2 == name { n++; hash=$1; if (length($1) != 64 || $1 ~ /[^[:xdigit:]]/) bad=1 } END { if (n > 1 || bad) print "invalid"; else if (n == 1) print hash; else print "absent" }' "$TMP/SHA256SUMS"
    }
    current_hash=$(manifest_hash cameshd-linux-arm64.tar.gz)
    legacy_hash=$(manifest_hash wmeshd-linux-arm64.tar.gz)
    [ "$current_hash" != invalid ] && [ "$legacy_hash" != invalid ] \
        || die "release SHA256SUMS has duplicate or invalid ARM64 archive hashes"
    legacy_release=false
    if [ "$current_hash" != absent ]; then
        archive=cameshd-linux-arm64.tar.gz; expected=$current_hash; release_bin="$TMP/bin/cameshd"
    elif [ "$legacy_hash" != absent ]; then
        archive=wmeshd-linux-arm64.tar.gz; expected=$legacy_hash; release_bin="$TMP/bin/wmeshd"
        legacy_release=true
    else
        die "release SHA256SUMS has no recognized ARM64 archive hash"
    fi
    dl "$RELEASE_URL/$archive" "$TMP/$archive" \
        || die "download failed from $RELEASE_URL/$archive"
    if command -v sha256sum >/dev/null 2>&1; then
        actual=$(sha256sum "$TMP/$archive" | awk '{print $1}')
    elif command -v shasum >/dev/null 2>&1; then
        actual=$(shasum -a 256 "$TMP/$archive" | awk '{print $1}')
    else
        die "need sha256sum or shasum to verify the release"
    fi
    [ "$actual" = "$expected" ] || die "release checksum mismatch"
    if $legacy_release; then
        # Only the published v0.1.0 stable package is recognized as legacy.
        [ "$actual" = 1d2e14a44ed304b3c5d8842cb119c4abf9dfb52c57ee291be1d80b1a8ae1978b ] \
            || die "unrecognized legacy release archive"
    fi
    info "release checksum verified"
    if $legacy_release; then archive_binary=./bin/wmeshd; else archive_binary=./bin/cameshd; fi
    tar -xzf "$TMP/$archive" -C "$TMP" "$archive_binary" ./files/etc/init.d/wmeshd ./files/etc/init.d/wmeshd-root-ap ./files/usr/libexec/wmeshd-root-ap ./files/etc/config/wmesh ./BUILD.txt \
        || die "release archive is missing required files"
    for extracted in "$release_bin" "$TMP/BUILD.txt" "$TMP/files/etc/init.d/wmeshd" "$TMP/files/etc/init.d/wmeshd-root-ap" "$TMP/files/usr/libexec/wmeshd-root-ap" "$TMP/files/etc/config/wmesh"; do
        [ -f "$extracted" ] && [ ! -L "$extracted" ] || die "release archive contains a missing or linked required file"
    done
    # OpenWrt BusyBox images may include hexdump without od. Read exact ELF
    # header bytes and fail closed if neither tool can do so.
    elf_hex() {
        offset=$1; count=$2
        if command -v hexdump >/dev/null 2>&1; then
            hexdump -s "$offset" -n "$count" -v -e '1/1 "%02x"' "$release_bin" 2>/dev/null
        elif command -v od >/dev/null 2>&1; then
            od -An -tx1 -j "$offset" -N "$count" "$release_bin" 2>/dev/null | tr -d ' \n'
        else
            die "need hexdump or od to verify release ELF header"
        fi
    }
    # Verify ELF magic (a SPA may return 200+HTML for missing paths).
    magic=$(elf_hex 0 4)
    [ "$magic" = "7f454c46" ] || die "release binary is not ELF"
    elf_class_data=$(elf_hex 4 2)
    elf_machine=$(elf_hex 18 2)
    [ "$elf_class_data" = "0201" ] && [ "$elf_machine" = "b700" ] \
        || die "release binary is not little-endian ARM64 ELF"
    declared_name=$(sed -n 's/^binary_name=//p' "$TMP/BUILD.txt")
    if $legacy_release; then
        [ -z "$declared_name" ] || die "legacy release build manifest has an unexpected binary name"
        [ "$(sed -n 's/^source_commit=//p' "$TMP/BUILD.txt")" = 11741e147c62f36acddaa4aeb7bec3da3505d92e ] \
            || die "legacy release build manifest has the wrong source commit"
    else
        [ "$declared_name" = cameshd ] || die "release build manifest has the wrong binary name"
    fi
    declared=$(sed -n 's/^binary_sha256=//p' "$TMP/BUILD.txt")
    [ -n "$declared" ] || die "release build manifest has no binary hash"
    if command -v sha256sum >/dev/null 2>&1; then
        binary_actual=$(sha256sum "$release_bin" | awk '{print $1}')
    else
        binary_actual=$(shasum -a 256 "$release_bin" | awk '{print $1}')
    fi
    [ "$binary_actual" = "$declared" ] || die "release binary does not match its build manifest"
    if $legacy_release; then
        # The checked stable init scripts refer to the old binary path. Change
        # only that exact path after verifying the archive and embedded hash.
        for init_file in "$TMP/files/etc/init.d/wmeshd" "$TMP/files/etc/init.d/wmeshd-root-ap" "$TMP/files/usr/libexec/wmeshd-root-ap"; do
            [ "$(grep -Fc /usr/sbin/wmeshd "$init_file")" = 1 ] \
                || die "legacy init script has an unexpected binary path contract"
            sed 's|/usr/sbin/wmeshd|/usr/sbin/cameshd|g' "$init_file" > "$init_file.new"
            mv -f "$init_file.new" "$init_file"
        done
    fi
}
install_binary() {
    info "installing $BIN_DST..."
    cp "$release_bin" "${BIN_DST}.new"; chmod 0755 "${BIN_DST}.new"
    mv -f "${BIN_DST}.new" "$BIN_DST"   # atomic to avoid ETXTBSY
}
install_config() {
    mkdir -p "$CONF_DIR"; chmod 0750 "$CONF_DIR"
    if [ -f "$CONF_FILE" ]; then info "config $CONF_FILE exists, not overwriting"; return; fi
    info "writing default config to $CONF_FILE"
    cat > "$CONF_FILE" <<'CONF'
# WantasticMesh configuration
# See https://aiwifimesh.wantastic.app/docs/documentation for details
# Uncomment and set the required values before starting the service.

# Network ID (required, 16 hex chars / 8 bytes, same on all nodes)
# WMESH_NET=

# Role: "controller" or "agent" (default: agent)
# WMESH_ROLE=agent

# Node identity (auto-generated from MAC if empty, 32 hex chars)
# WMESH_ID=

# --- Controller-only settings ---
# Agent keystore file (required for controller, lines of "nodeid-hex keyid key-hex")
# WMESH_AGENTS=/etc/wmesh/agents.txt

# --- Agent-only settings ---
# Controller node ID (required for agent, 32 hex chars)
# WMESH_CONTROLLER_ID=
# Key file (agent's 32-byte key, hex or raw)
# WMESH_KEY_FILE=/etc/wmesh/control.key
# Or set the key directly (hex, overrides WMESH_KEY_FILE)
# WMESH_KEY=

# Status JSON output (optional)
# WMESH_STATUS=/tmp/wmesh-status.json

# --- Backhaul configuration (optional, read from env by the binary) ---
# To roll back an existing installation: WMESH_DAEMON_BIN=/usr/bin/wmeshd
# WMESH_BACKHAUL_SSID=
# WMESH_BACKHAUL_RADIO=
# WMESH_BACKHAUL_FREQ=
# WMESH_BACKHAUL_KEY_FILE=/etc/wmesh/net.key
CONF
    chmod 0640 "$CONF_FILE"
}

install_openwrt_transaction() (
    # Stage on each destination filesystem. A failed stage never replaces a
    # running daemon; a failed commit restores all previously replaced files.
    set -eu
    mkdir -p /etc/wmeshd /etc/init.d /etc/config /usr/libexec
    chmod 0700 /etc/wmeshd
    suffix=".wmeshd-install.$$"
    changed=""
    targets="$BIN_DST $CONF_FILE"
    if ! $FLAG_NO_SERVICE; then
        targets="$targets /etc/init.d/wmeshd /etc/init.d/wmeshd-root-ap /usr/libexec/wmeshd-root-ap"
    fi
    rollback() {
        restore_ok=1
        if [ "${committed:-0}" != 1 ]; then
            for dest in $changed; do
                if [ -e "$dest$suffix.bak" ]; then
                    mv -f "$dest$suffix.bak" "$dest" || { warn "could not restore $dest; backup retained at $dest$suffix.bak"; restore_ok=0; }
                else
                    rm -f "$dest" || { warn "could not remove new $dest"; restore_ok=0; }
                fi
            done
        fi
        for dest in $targets; do
            rm -f "$dest$suffix.new"
            [ "$restore_ok" != 1 ] || rm -f "$dest$suffix.bak"
        done
    }
    trap rollback EXIT
    trap 'exit 1' HUP INT TERM
    cp "$release_bin" "$BIN_DST$suffix.new"; chmod 0755 "$BIN_DST$suffix.new"
    if [ -f "$CONF_FILE" ]; then
        info "config $CONF_FILE exists, not overwriting"
        if command -v uci >/dev/null 2>&1; then
            old_key=$(uci -q get wmesh.global.key_file 2>/dev/null || true)
            [ "$old_key" != /etc/wmeshd/net.key ] || warn "old relay key_file points to the shared wireless key; set it to /etc/wmeshd/control.key"
        fi
    else
        cp "$TMP/files/etc/config/wmesh" "$CONF_FILE$suffix.new"
        chmod 0644 "$CONF_FILE$suffix.new"
    fi
    if ! $FLAG_NO_SERVICE; then
        cp "$TMP/files/etc/init.d/wmeshd" "/etc/init.d/wmeshd$suffix.new"
        cp "$TMP/files/etc/init.d/wmeshd-root-ap" "/etc/init.d/wmeshd-root-ap$suffix.new"
        cp "$TMP/files/usr/libexec/wmeshd-root-ap" "/usr/libexec/wmeshd-root-ap$suffix.new"
        chmod 0755 "/etc/init.d/wmeshd$suffix.new" "/etc/init.d/wmeshd-root-ap$suffix.new" "/usr/libexec/wmeshd-root-ap$suffix.new"
    fi
    for dest in $targets; do
        [ ! -e "$dest" ] || cp -p "$dest" "$dest$suffix.bak"
    done
    for dest in /etc/init.d/wmeshd /etc/init.d/wmeshd-root-ap /usr/libexec/wmeshd-root-ap; do
        [ -e "$dest$suffix.new" ] || continue
        changed="$dest $changed"
        mv -f "$dest$suffix.new" "$dest"
    done
    if [ -e "$CONF_FILE$suffix.new" ]; then
        changed="$CONF_FILE $changed"
        mv -f "$CONF_FILE$suffix.new" "$CONF_FILE"
        info "installed disabled default $CONF_FILE"
    fi
    changed="$BIN_DST $changed"
    mv -f "$BIN_DST$suffix.new" "$BIN_DST"
    committed=1
    if ! $FLAG_NO_SERVICE; then
        /etc/init.d/wmeshd enable 2>/dev/null || true
        /etc/init.d/wmeshd-root-ap enable 2>/dev/null || true
    fi
)
install_service_systemd() {
    info "installing systemd unit..."
    cat > /etc/systemd/system/wmeshd.service <<'UNIT'
[Unit]
Description=WantasticMesh daemon
After=network.target
[Service]
Type=simple
EnvironmentFile=-/etc/wmesh/wmesh.conf
ExecStart=/bin/sh -c 'role=${WMESH_ROLE:-agent}; case $role in controller|root) role=controller ;; *) role=agent ;; esac; args="$role -net $WMESH_NET"; [ -n "${WMESH_ID:-}" ] && args="$args -id $WMESH_ID"; [ -n "${WMESH_STATUS:-}" ] && args="$args -status $WMESH_STATUS"; if [ "$role" = "controller" ]; then args="$args -agents $WMESH_AGENTS"; else args="$args -controller-id $WMESH_CONTROLLER_ID"; [ -n "${WMESH_KEY_FILE:-}" ] && args="$args -key-file $WMESH_KEY_FILE"; fi; exec "${WMESH_DAEMON_BIN:-/usr/bin/cameshd}" $args'
Restart=on-failure
RestartSec=5
[Install]
WantedBy=multi-user.target
UNIT
    systemctl daemon-reload 2>/dev/null || true
    systemctl enable wmeshd 2>/dev/null || true
}
install_service() {
    if $FLAG_NO_SERVICE; then info "skipping service setup (--no-service)"; return; fi
    if $HAS_SYSTEMD; then install_service_systemd
    else warn "no supported init system found; install a service manually"; fi
}

done_msg() {
    svc_line="(none installed)"; start_cmd="$BIN_DST"
    if $IS_OPENWRT && [ -x /etc/init.d/wmeshd ]; then
        svc_line="/etc/init.d/wmeshd (OpenWrt procd)"; start_cmd="/etc/init.d/wmeshd start"
    elif $HAS_SYSTEMD && [ -f /etc/systemd/system/wmeshd.service ]; then
        svc_line="wmeshd.service (systemd)"; start_cmd="systemctl start wmeshd"
    fi
    is_upgrade=false
    if $IS_OPENWRT && /etc/init.d/wmeshd status >/dev/null 2>&1; then
        is_upgrade=true; start_cmd="/etc/init.d/wmeshd restart"
    elif $HAS_SYSTEMD && systemctl is-active wmeshd >/dev/null 2>&1; then
        is_upgrade=true; start_cmd="systemctl restart wmeshd"
    fi
    printf '\n'; info "$(green 'WantasticMesh installed successfully!')"; printf '\n'
    info "Binary:  $BIN_DST"; info "Config:  $CONF_FILE"; info "Service: $svc_line"; printf '\n'
    if $IS_OPENWRT && [ -x /usr/sbin/wmeshd ]; then
        if $legacy_release; then
            info "Legacy /usr/sbin/wmeshd retained for manual rollback; this archive's init script does not support daemon_bin."
        else
            info "Legacy /usr/sbin/wmeshd retained for rollback (set wmesh.global.daemon_bin)."
        fi
    fi
    if $is_upgrade; then
        info "$(bold 'Upgrade detected.') Restart the service to use the new binary:"
        info "  $start_cmd"
    else
        info "Next steps:"
        info "  1. Edit $CONF_FILE"
        if $IS_OPENWRT; then
            info "  2. Set wmesh.global.net and the root or relay role with UCI"
            info "  3. Enable: uci set wmesh.global.enabled=1; uci commit wmesh"
        else
            info "  2. Set WMESH_NET (must be same on all nodes)"
            info "  3. Set WMESH_ROLE=controller on ONE node, agent on the rest"
        fi
        info "  4. Start: $start_cmd"
    fi
    printf '\n'; info "Docs: $BASE_URL"; printf '\n'
}

detect_platform
if $FLAG_UNINSTALL; then need_root; do_uninstall; fi
banner; need_root; check_deps
info "platform: $OS/$ARCH"
$IS_OPENWRT && info "OpenWrt detected"
$IS_QSDK && info "QSDK (QCA Wi-Fi) detected"
download_archive
if $IS_OPENWRT; then
    install_openwrt_transaction
else
    install_binary; install_config; install_service
fi
done_msg

#!/bin/sh
# A pre-existing fallback AP is not proven ours merely by being idle and down.
# Use a fake net tree and command log; never touch a router or real interface.
set -eu
cd "$(dirname "$0")/.."
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT HUP INT TERM
mkdir -p "$fixture/net/wmbh1" "$fixture/mock"
cat > "$fixture/mock/iw" <<'MOCK'
#!/bin/sh
printf 'iw %s\n' "$*" >> "$MOCK_TRACE"
exit 0
MOCK
cat > "$fixture/mock/uci" <<'MOCK'
#!/bin/sh
printf 'uci %s\n' "$*" >> "$MOCK_TRACE"
exit 0
MOCK
chmod +x "$fixture/mock/iw" "$fixture/mock/uci"
sed "s#/sys/class/net#$fixture/net#g" \
    tools/t2-activate-root-ap-guarded.sh > "$fixture/subject"

reject_existing() {
    : > "$fixture/commands"
    if PATH="$fixture/mock:$PATH" MOCK_TRACE="$fixture/commands" \
       ARCHIVE=/no/archive \
       ARCHIVE_SHA256=0 SAVE_DIR=/root/wmeshd-candidate12-ownership-test \
       sh "$fixture/subject" > "$fixture/output" 2>&1; then
        echo 'FAIL existing wmbh1 was accepted' >&2
        exit 1
    fi
    grep -q 'wmbh1 already exists; refusing' "$fixture/output"
    test ! -s "$fixture/commands"
}

reject_existing
rmdir "$fixture/net/wmbh1"
ln -s missing "$fixture/net/wmbh1"
reject_existing
echo 'PASS existing idle AP and dangling interface symlink rejected before iw or UCI; no deletion'

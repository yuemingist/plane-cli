#!/bin/sh
# Isolated acceptance tests for scripts/install-local.sh (S0.2).
set -eu

REPO_ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
SRC_BIN="$REPO_ROOT/.bin/out/plane-cli-darwin-arm64"
[ -x "$SRC_BIN" ] || { echo "missing $SRC_BIN; run sh scripts/local-v1.sh darwin" >&2; exit 1; }

TMP_ROOT=$(python3 -c 'import os, tempfile; print(os.path.realpath(tempfile.mkdtemp()))')
trap 'rm -rf "$TMP_ROOT"' EXIT

HOME_A="$TMP_ROOT/home_a"
BIN_A="$HOME_A/.local/bin"
STATE_A="$HOME_A/.local/share/haveshu-plane-cli"
mkdir -p "$BIN_A"

# 1. Install into isolated user directory and run from outside repo without Docker.
HOME="$HOME_A" PATH="$BIN_A:/usr/bin:/bin" HAVESHU_BIN_DIR="$BIN_A" HAVESHU_INSTALL_STATE_DIR="$STATE_A" \
  sh "$REPO_ROOT/scripts/install-local.sh" install

(
  cd "$TMP_ROOT"
  out=$(HOME="$HOME_A" PATH="$BIN_A:/usr/bin:/bin" plane-cli version)
  python3 - "$out" <<'PY'
import json, sys
d = json.loads(sys.argv[1])["data"]
assert d["origin"] == "yuemingist/plane-cli"
assert d["mode"] == "local-v1-readonly"
assert (d["os"], d["arch"]) == ("darwin", "arm64")
PY
  HOME="$HOME_A" PATH="$BIN_A:/usr/bin:/bin" plane-cli commands >/dev/null
  HOME="$HOME_A" PATH="$BIN_A:/usr/bin:/bin" plane-cli work-item list --help >/dev/null
)
echo "PASS S0.2-1: fresh-dir install & offline commands"

# 2. Create user daily profile data and verify uninstall preserves it.
(
  cd "$TMP_ROOT"
  HOME="$HOME_A" PATH="$BIN_A:/usr/bin:/bin" plane-cli profile set dev-pm \
    --base-url http://127.0.0.1:8000 --workspace demo \
    --project 11111111-1111-4111-8111-111111111111 --role pm --default >/dev/null
)
PROFILE_FILE="$HOME_A/Library/Application Support/haveshu-plane-cli/profiles.json"
[ -f "$PROFILE_FILE" ] || { echo "missing profile file $PROFILE_FILE" >&2; exit 1; }

# 3. Simulate upgrade + rollback between two distinct HaveShu binaries.
# Create a mock older HaveShu binary (shell wrapper outputting HaveShu version JSON) to verify backup/restore hashes.
OLD_BIN="$TMP_ROOT/old-haveshu-bin"
cat > "$OLD_BIN" <<'EOF'
#!/bin/sh
if [ "${1:-}" = "version" ]; then
  printf '{"schema_version":1,"data":{"version":"dev","commit":"0000000000000000000000000000000000000000","go_version":"go1.27.5","os":"darwin","arch":"arm64","mode":"local-v1-readonly","origin":"yuemingist/plane-cli"},"meta":{"command":"version","status":"completed"}}\n'
  exit 0
fi
exit 0
EOF
chmod 755 "$OLD_BIN"
OLD_SHA=$(shasum -a 256 "$OLD_BIN" | awk '{print $1}')
NEW_SHA=$(shasum -a 256 "$SRC_BIN" | awk '{print $1}')

HOME_B="$TMP_ROOT/home_b"
BIN_B="$HOME_B/.local/bin"
STATE_B="$HOME_B/.local/share/haveshu-plane-cli"
mkdir -p "$BIN_B"
HOME="$HOME_B" PATH="$BIN_B:/usr/bin:/bin" HAVESHU_BIN_DIR="$BIN_B" HAVESHU_INSTALL_STATE_DIR="$STATE_B" HAVESHU_SOURCE_BIN="$OLD_BIN" \
  sh "$REPO_ROOT/scripts/install-local.sh" install >/dev/null
[ "$(shasum -a 256 "$BIN_B/plane-cli" | awk '{print $1}')" = "$OLD_SHA" ]

HOME="$HOME_B" PATH="$BIN_B:/usr/bin:/bin" HAVESHU_BIN_DIR="$BIN_B" HAVESHU_INSTALL_STATE_DIR="$STATE_B" HAVESHU_SOURCE_BIN="$SRC_BIN" \
  sh "$REPO_ROOT/scripts/install-local.sh" upgrade >/dev/null
[ "$(shasum -a 256 "$BIN_B/plane-cli" | awk '{print $1}')" = "$NEW_SHA" ]

HOME="$HOME_B" PATH="$BIN_B:/usr/bin:/bin" HAVESHU_BIN_DIR="$BIN_B" HAVESHU_INSTALL_STATE_DIR="$STATE_B" \
  sh "$REPO_ROOT/scripts/install-local.sh" rollback >/dev/null
[ "$(shasum -a 256 "$BIN_B/plane-cli" | awk '{print $1}')" = "$OLD_SHA" ]
echo "PASS S0.2-2: upgrade and rollback sha256 verified"

# 4. Refuse to overwrite or uninstall an unmanaged/upstream binary.
UPSTREAM_DIR="$TMP_ROOT/upstream_home/.local/bin"
UPSTREAM_STATE="$TMP_ROOT/upstream_home/.local/share/haveshu-plane-cli"
mkdir -p "$UPSTREAM_DIR"
cat > "$UPSTREAM_DIR/plane-cli" <<'EOF'
#!/bin/sh
printf '{"schema_version":1,"data":{"version":"2.0.2","commit":"9fba65c","os":"darwin","arch":"arm64"}}\n'
EOF
chmod 755 "$UPSTREAM_DIR/plane-cli"
if HOME="$TMP_ROOT/upstream_home" PATH="$UPSTREAM_DIR:/usr/bin:/bin" HAVESHU_BIN_DIR="$UPSTREAM_DIR" HAVESHU_INSTALL_STATE_DIR="$UPSTREAM_STATE" \
  sh "$REPO_ROOT/scripts/install-local.sh" install 2>/dev/null; then
  echo "FAIL: install overwrote unmanaged binary" >&2
  exit 1
fi
if HOME="$TMP_ROOT/upstream_home" PATH="$UPSTREAM_DIR:/usr/bin:/bin" HAVESHU_BIN_DIR="$UPSTREAM_DIR" HAVESHU_INSTALL_STATE_DIR="$UPSTREAM_STATE" \
  sh "$REPO_ROOT/scripts/install-local.sh" uninstall 2>/dev/null; then
  echo "FAIL: uninstall removed unmanaged binary" >&2
  exit 1
fi
[ -x "$UPSTREAM_DIR/plane-cli" ]
echo "PASS S0.2-3: refused to overwrite/uninstall upstream binary"

# 5. Multi-arch controlled mode selection & uninstall preserving user daily config file.
CTL_BIN="$REPO_ROOT/.bin/out/plane-cli-controlled-darwin-arm64"
if [ -x "$CTL_BIN" ]; then
  HOME_C="$TMP_ROOT/home_c"
  BIN_C="$HOME_C/.local/bin"
  STATE_C="$HOME_C/.local/share/haveshu-plane-cli"
  mkdir -p "$BIN_C"
  HOME="$HOME_C" PATH="$BIN_C:/usr/bin:/bin" HAVESHU_BIN_DIR="$BIN_C" HAVESHU_INSTALL_STATE_DIR="$STATE_C" \
    sh "$REPO_ROOT/scripts/install-local.sh" install --controlled >/dev/null
  ctl_ver=$(HOME="$HOME_C" PATH="$BIN_C:/usr/bin:/bin" plane-cli version)
  python3 - "$ctl_ver" <<'PY'
import json, sys
d = json.loads(sys.argv[1])["data"]
assert d["mode"] == "local-v1-controlled" and (d["os"], d["arch"]) == ("darwin", "arm64")
PY
  echo "PASS S7.2-1: multi-arch auto-resolved controlled binary install"
fi

# 6. Verify cross-platform OS/Arch validation rejects mismatched binary metadata.
if HOME="$HOME_A" PATH="$BIN_A:/usr/bin:/bin" HAVESHU_BIN_DIR="$BIN_A" HAVESHU_INSTALL_STATE_DIR="$STATE_A" \
   HAVESHU_TARGET_OS="linux" HAVESHU_TARGET_ARCH="amd64" HAVESHU_SOURCE_BIN="$SRC_BIN" \
   sh "$REPO_ROOT/scripts/install-local.sh" upgrade 2>/dev/null; then
  echo "FAIL: installer accepted mismatched os/arch binary" >&2
  exit 1
fi
echo "PASS S7.2-2: rejected mismatched platform binary"

# 7. Uninstall HaveShu binary and verify user daily config file stays intact.
HOME="$HOME_A" PATH="$BIN_A:/usr/bin:/bin" HAVESHU_BIN_DIR="$BIN_A" HAVESHU_INSTALL_STATE_DIR="$STATE_A" \
  sh "$REPO_ROOT/scripts/install-local.sh" uninstall
[ ! -e "$BIN_A/plane-cli" ]
[ ! -e "$STATE_A" ]
[ -f "$PROFILE_FILE" ]
echo "PASS S0.2-4: uninstall preserved user profile data"

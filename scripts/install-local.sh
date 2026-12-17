#!/bin/sh
# HaveShu locked plane-cli user-directory installer for macOS & Linux (arm64 / amd64).
# Supports install, upgrade, rollback, uninstall, and status checks without
# overwriting upstream/unmanaged binaries or deleting user configuration data.
set -eu

REPO_ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
BIN_NAME=${HAVESHU_BIN_NAME:-"plane-cli"}
case "$BIN_NAME" in
  ""|*/*|*" "*)
    printf '无效的 HAVESHU_BIN_NAME=%s\n' "$BIN_NAME" >&2
    exit 2
    ;;
esac
BIN_DIR=${HAVESHU_BIN_DIR:-"$HOME/.local/bin"}
STATE_SUBDIR="haveshu-plane-cli"
if [ "$BIN_NAME" != "plane-cli" ]; then
  STATE_SUBDIR="haveshu-$BIN_NAME"
fi
STATE_DIR=${HAVESHU_INSTALL_STATE_DIR:-"$HOME/.local/share/$STATE_SUBDIR"}
DEST="$BIN_DIR/$BIN_NAME"
MANIFEST="$STATE_DIR/install-manifest.json"
BACKUP_DIR="$STATE_DIR/backups"
TARGET_MODE=${HAVESHU_MODE:-"readonly"}

detect_host_platform() {
  os_raw=${HAVESHU_TARGET_OS:-$(uname -s)}
  arch_raw=${HAVESHU_TARGET_ARCH:-$(uname -m)}
  case "$os_raw" in
    Darwin|darwin) TARGET_OS="darwin" ;;
    Linux|linux) TARGET_OS="linux" ;;
    *)
      printf '当前仅支持 macOS 与 Linux（检测到 OS=%s）。\n' "$os_raw" >&2
      exit 1
      ;;
  esac
  case "$arch_raw" in
    arm64|aarch64) TARGET_ARCH="arm64" ;;
    x86_64|amd64) TARGET_ARCH="amd64" ;;
    *)
      printf '当前仅支持 arm64 与 amd64（检测到 ARCH=%s）。\n' "$arch_raw" >&2
      exit 1
      ;;
  esac
}

resolve_source_paths() {
  detect_host_platform
  case "$TARGET_MODE" in
    readonly)
      BUILD_TARGET="${TARGET_OS}-${TARGET_ARCH}"
      DEFAULT_BIN="$REPO_ROOT/.bin/out/plane-cli-${TARGET_OS}-${TARGET_ARCH}"
      ;;
    controlled)
      BUILD_TARGET="${TARGET_OS}-${TARGET_ARCH}-controlled"
      DEFAULT_BIN="$REPO_ROOT/.bin/out/plane-cli-controlled-${TARGET_OS}-${TARGET_ARCH}"
      ;;
    *)
      printf '不支持的 HAVESHU_MODE=%s（仅限 readonly / controlled）。\n' "$TARGET_MODE" >&2
      exit 2
      ;;
  esac
  SOURCE_BIN=${HAVESHU_SOURCE_BIN:-"$DEFAULT_BIN"}
}

usage() {
  cat >&2 <<'EOF'
用法: sh scripts/install-local.sh <install|upgrade|rollback|uninstall|status> [--build] [--controlled]
环境变量（可选）:
  HAVESHU_BIN_DIR            安装目录（默认 ~/.local/bin）
  HAVESHU_BIN_NAME           安装命令名（默认 plane-cli，如 plane-cli-prod）
  HAVESHU_INSTALL_STATE_DIR  安装元数据与回退备份目录（默认 ~/.local/share/haveshu-plane-cli）
  HAVESHU_MODE               安装模式 readonly（默认）或 controlled
  HAVESHU_SOURCE_BIN         源二进制路径（默认按当前 OS/Arch 与模式自动匹配 .bin/out/ 下产物）
  HAVESHU_TARGET_OS          覆盖平台 OS（darwin / linux）
  HAVESHU_TARGET_ARCH        覆盖平台架构（arm64 / amd64）
EOF
  exit 2
}

sha256_file() {
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  elif command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    python3 -c 'import hashlib, sys; print(hashlib.sha256(open(sys.argv[1], "rb").read()).hexdigest())' "$1"
  fi
}

inspect_binary_json() {
  bin_path=$1
  env -i PATH=/usr/bin:/bin HOME=/nonexistent "$bin_path" version </dev/null 2>/dev/null || true
}

is_haveshu_managed() {
  bin_path=$1
  ver_json=$(inspect_binary_json "$bin_path")
  python3 - "$ver_json" "$MANIFEST" "$bin_path" <<'PY'
import json, pathlib, subprocess, sys
ver_raw, manifest_path, bin_path = sys.argv[1:4]
try:
    data = json.loads(ver_raw).get("data", {})
except Exception:
    data = {}
if data.get("origin") == "yuemingist/plane-cli" and data.get("mode") in ("local-v1-readonly", "local-v1-controlled"):
    sys.exit(0)
mp = pathlib.Path(manifest_path)
if mp.is_file():
    try:
        m = json.loads(mp.read_text())
        if m.get("binary_path") == bin_path:
            sha = subprocess.check_output(["shasum", "-a", "256", bin_path], text=True).split()[0]
            if sha == m.get("sha256"):
                sys.exit(0)
    except Exception:
        pass
sys.exit(1)
PY
}

check_path_conflicts() {
  printf '=== PATH 与同名前缀检查 ===\n'
  active=$(command -v "$BIN_NAME" 2>/dev/null || true)
  printf '当前 PATH 命中: %s\n' "${active:-未命中}"
  in_path=0
  old_ifs=$IFS
  IFS=:
  for dir in $PATH; do
    [ -z "$dir" ] && continue
    if [ "$dir" = "$BIN_DIR" ]; then
      in_path=1
    fi
    cand="$dir/$BIN_NAME"
    if [ -x "$cand" ]; then
      ver=$(inspect_binary_json "$cand")
      sha=$(sha256_file "$cand")
      if is_haveshu_managed "$cand"; then
        tag="HaveShu锁定版"
      else
        tag="上游或未纳管二进制"
      fi
      printf '  - %s [%s] sha256=%s\n    version=%s\n' "$cand" "$tag" "$sha" "${ver:-<无法解析>}"
    fi
  done
  IFS=$old_ifs
  if [ "$in_path" -eq 0 ]; then
    printf '提示: %s 尚不在当前 PATH 中，请将 export PATH="%s:$PATH" 加入 ~/.zshrc\n' "$BIN_DIR" "$BIN_DIR"
  fi
  if [ -n "$active" ] && [ "$active" != "$DEST" ]; then
    printf '警告: PATH 中 %s 优先级高于 %s，请调整 PATH 顺序以避免误调上游或旧版二进制。\n' "$active" "$DEST" >&2
  fi
}

ensure_source_binary() {
  do_build=$1
  resolve_source_paths
  if [ "$do_build" = "1" ]; then
    (cd "$REPO_ROOT" && sh scripts/local-v1.sh "$BUILD_TARGET")
  fi
  if [ ! -x "$SOURCE_BIN" ]; then
    printf '缺少源二进制 %s；请先执行 sh scripts/local-v1.sh %s 或传 --build\n' "$SOURCE_BIN" "$BUILD_TARGET" >&2
    exit 1
  fi
  ver_json=$(inspect_binary_json "$SOURCE_BIN")
  want_mode="local-v1-$TARGET_MODE"
  python3 - "$ver_json" "$TARGET_OS" "$TARGET_ARCH" "$want_mode" <<'PY'
import json, sys
ver_raw, want_os, want_arch, want_mode = sys.argv[1:5]
try:
    d = json.loads(ver_raw)["data"]
except Exception as e:
    raise SystemExit(f"源二进制 version 输出异常: {e}")
assert d.get("origin") == "yuemingist/plane-cli", f"来源不匹配: {d}"
assert d.get("mode") == want_mode, f"模式不匹配（期望 {want_mode}）: {d}"
assert d.get("os") == want_os and d.get("arch") == want_arch, f"架构不匹配（期望 {want_os}/{want_arch}）: {d}"
PY
}

write_manifest() {
  bin_path=$1
  sha=$2
  prev_json=$3
  ver_json=$(inspect_binary_json "$bin_path")
  python3 - "$MANIFEST" "$bin_path" "$sha" "$ver_json" "$prev_json" <<'PY'
import datetime, json, pathlib, sys
manifest_path, bin_path, sha, ver_raw, prev_raw = sys.argv[1:6]
d = json.loads(ver_raw)["data"]
entry = {
    "origin": d.get("origin"),
    "mode": d.get("mode"),
    "version": d.get("version"),
    "commit": d.get("commit"),
    "os": d.get("os"),
    "arch": d.get("arch"),
    "sha256": sha,
    "binary_path": bin_path,
    "installed_at": datetime.datetime.now(datetime.timezone.utc).isoformat(),
}
if prev_raw:
    entry["previous"] = json.loads(prev_raw)
p = pathlib.Path(manifest_path)
p.parent.mkdir(parents=True, exist_ok=True)
p.write_text(json.dumps(entry, indent=2, ensure_ascii=False) + "\n")
PY
}

atomic_install_file() {
  src=$1
  dst=$2
  mkdir -p "$(dirname "$dst")"
  tmp="$dst.tmp.$$"
  cp "$src" "$tmp"
  chmod 755 "$tmp"
  mv -f "$tmp" "$dst"
}

do_install_or_upgrade() {
  action=$1
  do_build=$2
  detect_host_platform
  ensure_source_binary "$do_build"
  mkdir -p "$BIN_DIR" "$BACKUP_DIR"
  chmod 700 "$STATE_DIR" "$BACKUP_DIR"

  new_sha=$(sha256_file "$SOURCE_BIN")
  prev_json=""

  if [ -e "$DEST" ] || [ -L "$DEST" ]; then
    if ! is_haveshu_managed "$DEST"; then
      printf '拒绝覆盖：%s 已存在且非 HaveShu 锁定版（可能为上游或其他来源二进制）。请先手动移走后再安装。\n' "$DEST" >&2
      exit 1
    fi
    if [ "$action" = "install" ]; then
      cur_sha=$(sha256_file "$DEST")
      if [ "$cur_sha" = "$new_sha" ]; then
        printf '已是最新安装版本：%s (sha256=%s)\n' "$DEST" "$cur_sha"
        check_path_conflicts
        return 0
      fi
      printf '检测到已安装旧版 HaveShu 二进制，请使用 upgrade 命令升级（保留回退备份）。\n' >&2
      exit 1
    fi
    cur_sha=$(sha256_file "$DEST")
    if [ "$cur_sha" = "$new_sha" ]; then
      printf '当前版本与目标构建一致，无需升级 (sha256=%s)\n' "$cur_sha"
      return 0
    fi
    backup_file="$BACKUP_DIR/plane-cli.$cur_sha"
    cp "$DEST" "$backup_file"
    chmod 700 "$backup_file"
    cur_ver=$(inspect_binary_json "$DEST")
    prev_json=$(python3 - "$cur_ver" "$cur_sha" "$backup_file" <<'PY'
import json, sys
d = {}
try:
    d = json.loads(sys.argv[1]).get("data", {})
except Exception:
    pass
print(json.dumps({"commit": d.get("commit", "unknown"), "sha256": sys.argv[2], "backup_path": sys.argv[3]}))
PY
)
  elif [ "$action" = "upgrade" ]; then
    printf '未找到现有 HaveShu 安装 (%s)，请先执行 install。\n' "$DEST" >&2
    exit 1
  fi

  atomic_install_file "$SOURCE_BIN" "$DEST"
  write_manifest "$DEST" "$new_sha" "$prev_json"
  printf '%s 成功: %s (sha256=%s)\n' "$action" "$DEST" "$new_sha"
  if [ "$action" = "upgrade" ]; then
    for host in "$HOME/.agents/skills" "$HOME/.codex/skills" "$HOME/.claude/skills"; do
      if [ -f "$host/plane-cli/skill-metadata.json" ]; then
        printf '提示: 检测到已安装 Skill (%s/plane-cli)，请按需运行: %s skill install --skills-dir "%s" --overwrite --yes\n' "$host" "$BIN_NAME" "$host"
        break
      fi
    done
  fi
  check_path_conflicts
}

do_rollback() {
  detect_host_platform
  if [ ! -f "$MANIFEST" ]; then
    printf '缺少安装清单 %s，无法回退。\n' "$MANIFEST" >&2
    exit 1
  fi
  if [ -e "$DEST" ] && ! is_haveshu_managed "$DEST"; then
    printf '拒绝回退：%s 非 HaveShu 纳管二进制。\n' "$DEST" >&2
    exit 1
  fi
  prev_info=$(python3 - "$MANIFEST" <<'PY'
import json, sys
m = json.load(open(sys.argv[1]))
p = m.get("previous")
if not p or not p.get("backup_path") or not p.get("sha256"):
    raise SystemExit("无可用回退版本记录")
print(p["backup_path"], p["sha256"])
PY
)
  backup_path=${prev_info%% *}
  want_sha=${prev_info#* }
  if [ ! -f "$backup_path" ]; then
    printf '缺少回退备份文件 %s\n' "$backup_path" >&2
    exit 1
  fi
  actual_sha=$(sha256_file "$backup_path")
  if [ "$actual_sha" != "$want_sha" ]; then
    printf '备份校验失败：期望 %s，实际 %s\n' "$want_sha" "$actual_sha" >&2
    exit 1
  fi
  atomic_install_file "$backup_path" "$DEST"
  write_manifest "$DEST" "$actual_sha" ""
  printf '回退成功: %s (sha256=%s)\n' "$DEST" "$actual_sha"
  check_path_conflicts
}

do_uninstall() {
  if [ -e "$DEST" ] || [ -L "$DEST" ]; then
    if ! is_haveshu_managed "$DEST"; then
      printf '拒绝卸载：%s 非 HaveShu 锁定版二进制，已保护保留。\n' "$DEST" >&2
      exit 1
    fi
    rm -f "$DEST"
    printf '已卸载二进制: %s\n' "$DEST"
  else
    printf '未发现已安装的 %s\n' "$DEST"
  fi
  if [ -d "$STATE_DIR" ]; then
    rm -rf "$STATE_DIR"
    printf '已清理安装元数据目录: %s\n' "$STATE_DIR"
  fi
  printf '用户配置与日常数据未受影响（保留于用户配置目录 haveshu-plane-cli）。\n'
}

cmd=${1:-}
[ -z "$cmd" ] && usage
shift
do_build=0
for arg in "$@"; do
  case "$arg" in
    --build) do_build=1 ;;
    --controlled) TARGET_MODE="controlled" ;;
    *) usage ;;
  esac
done

case "$cmd" in
  install|upgrade) do_install_or_upgrade "$cmd" "$do_build" ;;
  rollback) do_rollback ;;
  uninstall) do_uninstall ;;
  status|check)
    check_path_conflicts
    if [ -f "$MANIFEST" ]; then
      printf '=== 安装清单 (%s) ===\n' "$MANIFEST"
      cat "$MANIFEST"
    fi
    ;;
  *) usage ;;
esac

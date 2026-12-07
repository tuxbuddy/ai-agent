#!/usr/bin/env bash
# tuxai-agent 安装脚本：适用于 Ubuntu / Debian / CentOS / Rocky / OpenCloudOS 等。
#
# 用法：
#   sudo bash scripts/install.sh                      # 从 ./bin/tuxai 安装
#   DOWNLOAD_URL=... bash scripts/install.sh          # 先下载再安装（可选 SHA256 校验）
#
# 布局与 deb/rpm 包一致：
#   /usr/bin/tuxai
#   /usr/share/tuxai_agent/config.json.template
#   /usr/share/tuxai_agent/subagents.json.template
#   /usr/share/tuxai_agent/skills/...
set -euo pipefail

PREFIX="${PREFIX:-/usr}"
BIN="${BIN:-/usr/bin/tuxai}"
SHARE_DIR="${SHARE_DIR:-$PREFIX/share/tuxai_agent}"
DOWNLOAD_URL="${DOWNLOAD_URL:-}"
SHA256="${SHA256:-}"

if [ "$(id -u)" -ne 0 ]; then
  echo "错误：请用 root/sudo 运行本脚本" >&2
  exit 1
fi

tmp_bin="$(mktemp /tmp/tuxai-install.XXXXXX)"
trap 'rm -f "$tmp_bin"' EXIT

if [ -n "$DOWNLOAD_URL" ]; then
  echo "==> 下载 $DOWNLOAD_URL"
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$DOWNLOAD_URL" -o "$tmp_bin"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$tmp_bin" "$DOWNLOAD_URL"
  else
    echo "错误：需要 curl 或 wget 之一" >&2
    exit 1
  fi
else
  if [ ! -x "$(dirname "$0")/../bin/tuxai" ]; then
    echo "错误：找不到 bin/tuxai；先执行 make build-release 或设置 DOWNLOAD_URL" >&2
    exit 1
  fi
  cp "$(dirname "$0")/../bin/tuxai" "$tmp_bin"
fi

if [ -n "$SHA256" ]; then
  echo "==> 校验 sha256"
  echo "$SHA256  $tmp_bin" | sha256sum -c -
fi

echo "==> 安装 $BIN"
install -d -m 755 "$(dirname "$BIN")"
install -m 755 "$tmp_bin" "$BIN"

echo "==> 安装配置模板到 $SHARE_DIR"
install -d -m 755 "$SHARE_DIR/skills"
repo="$(cd "$(dirname "$0")/.." && pwd)"
if [ -f "$repo/configs/tuxai_agent/config.json" ]; then
  install -m 644 "$repo/configs/tuxai_agent/config.json" "$SHARE_DIR/config.json.template"
fi
if [ -f "$repo/configs/tuxai_agent/subagents.json" ]; then
  install -m 644 "$repo/configs/tuxai_agent/subagents.json" "$SHARE_DIR/subagents.json.template"
fi
if [ -d "$repo/configs/tuxai_agent/skills" ]; then
  cp -r "$repo/configs/tuxai_agent/skills/." "$SHARE_DIR/skills/"
fi

# 每用户配置种子（存在则不覆盖）
for home in /root /home/*; do
  [ -d "$home" ] || continue
  cfg_dir="$home/.tuxai_agent"
  if [ ! -f "$cfg_dir/config.json" ] && [ -f "$SHARE_DIR/config.json.template" ]; then
    mkdir -p "$cfg_dir"
    cp "$SHARE_DIR/config.json.template" "$cfg_dir/config.json"
    chown -R "$(stat -c '%U:%G' "$home")" "$cfg_dir" 2>/dev/null || true
  fi
done

echo "==> 完成。运行: tuxai  （配置: ~/.tuxai_agent/config.json）"

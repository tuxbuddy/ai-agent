#!/usr/bin/env bash
# ai-agent 安装脚本：适用于 Ubuntu / Debian / CentOS / Rocky / OpenCloudOS 等。
#
# 用法：
#   sudo bash scripts/install.sh                      # 从 ./bin/ai-agent 安装
#   DOWNLOAD_URL=... bash scripts/install.sh          # 先下载再安装（可选 SHA256 校验）
#
# 布局与 deb/rpm 包一致：
#   /usr/bin/ai-agent
#   /usr/share/ai_agent/config.yaml.template
#   /usr/share/ai_agent/subagents.yaml.template
#   /usr/share/ai_agent/skills/...
set -euo pipefail

PREFIX="${PREFIX:-/usr}"
BIN="${BIN:-/usr/bin/ai-agent}"
SHARE_DIR="${SHARE_DIR:-$PREFIX/share/ai_agent}"
DOWNLOAD_URL="${DOWNLOAD_URL:-}"
SHA256="${SHA256:-}"

if [ "$(id -u)" -ne 0 ]; then
  echo "错误：请用 root/sudo 运行本脚本" >&2
  exit 1
fi

tmp_bin="$(mktemp /tmp/ai-agent-install.XXXXXX)"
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
  if [ ! -x "$(dirname "$0")/../bin/ai-agent" ]; then
    echo "错误：找不到 bin/ai-agent；先执行 make build-release 或设置 DOWNLOAD_URL" >&2
    exit 1
  fi
  cp "$(dirname "$0")/../bin/ai-agent" "$tmp_bin"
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
if [ -f "$repo/etc/ai_agent/config.yaml" ]; then
  install -m 644 "$repo/etc/ai_agent/config.yaml" "$SHARE_DIR/config.yaml.template"
fi
if [ -f "$repo/etc/ai_agent/subagents.yaml" ]; then
  install -m 644 "$repo/etc/ai_agent/subagents.yaml" "$SHARE_DIR/subagents.yaml.template"
fi
if [ -d "$repo/etc/ai_agent/skills" ]; then
  cp -r "$repo/etc/ai_agent/skills/." "$SHARE_DIR/skills/"
fi

# 每用户配置种子（存在则不覆盖；保留 legacy config.json 安装）
for home in /root /home/*; do
  [ -d "$home" ] || continue
  cfg_dir="$home/.ai_agent"
  if [ ! -f "$cfg_dir/config.yaml" ] && [ ! -f "$cfg_dir/config.json" ] && [ -f "$SHARE_DIR/config.yaml.template" ]; then
    mkdir -p "$cfg_dir"
    cp "$SHARE_DIR/config.yaml.template" "$cfg_dir/config.yaml"
    chown -R "$(stat -c '%U:%G' "$home")" "$cfg_dir" 2>/dev/null || true
  fi
  if [ ! -f "$cfg_dir/subagents.yaml" ] && [ ! -f "$cfg_dir/subagents.json" ] && [ -f "$SHARE_DIR/subagents.yaml.template" ]; then
    mkdir -p "$cfg_dir"
    cp "$SHARE_DIR/subagents.yaml.template" "$cfg_dir/subagents.yaml"
    chown -R "$(stat -c '%U:%G' "$home")" "$cfg_dir" 2>/dev/null || true
  fi
done

echo "==> 完成。运行: ai-agent  （配置: ~/.ai_agent/config.yaml）"

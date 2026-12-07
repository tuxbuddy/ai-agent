#!/bin/sh
# 包管理器 postinstall：为每个已有 home 目录种子 ~/.tuxai_agent/config.json（不覆盖）。
set -e
SHARE_DIR=/usr/share/tuxai_agent
for home in /root /home/*; do
    [ -d "$home" ] || continue
    cfg_dir="$home/.tuxai_agent"
    if [ ! -f "$cfg_dir/config.json" ] && [ -f "$SHARE_DIR/config.json.template" ]; then
        mkdir -p "$cfg_dir"
        cp "$SHARE_DIR/config.json.template" "$cfg_dir/config.json"
        owner="$(stat -c '%U:%G' "$home" 2>/dev/null || true)"
        if [ -n "$owner" ]; then
            chown -R "$owner" "$cfg_dir" || true
        fi
    fi
done
exit 0

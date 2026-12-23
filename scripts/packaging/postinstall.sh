#!/bin/sh
# 包管理器 postinstall：为每个已有 home 目录种子 ~/.ai_agent/config.yaml 与 subagents.yaml（不覆盖；保留 legacy .json 安装）。
set -e
SHARE_DIR=/usr/share/ai_agent
for home in /root /home/*; do
    [ -d "$home" ] || continue
    cfg_dir="$home/.ai_agent"
    if [ ! -f "$cfg_dir/config.yaml" ] && [ ! -f "$cfg_dir/config.json" ] && [ -f "$SHARE_DIR/config.yaml.template" ]; then
        mkdir -p "$cfg_dir"
        cp "$SHARE_DIR/config.yaml.template" "$cfg_dir/config.yaml"
        owner="$(stat -c '%U:%G' "$home" 2>/dev/null || true)"
        if [ -n "$owner" ]; then
            chown -R "$owner" "$cfg_dir" || true
        fi
    fi
    if [ ! -f "$cfg_dir/subagents.yaml" ] && [ ! -f "$cfg_dir/subagents.json" ] && [ -f "$SHARE_DIR/subagents.yaml.template" ]; then
        mkdir -p "$cfg_dir"
        cp "$SHARE_DIR/subagents.yaml.template" "$cfg_dir/subagents.yaml"
        owner="$(stat -c '%U:%G' "$home" 2>/dev/null || true)"
        if [ -n "$owner" ]; then
            chown -R "$owner" "$cfg_dir" || true
        fi
    fi
done
exit 0

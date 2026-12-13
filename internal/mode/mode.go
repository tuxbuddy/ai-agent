// Package mode 实现 ai-agent 的三种显式运行模式（issue #3）：
//
//	local   —— 独立运行（默认）：本地模型、本地会话、本地工具，行为与
//	           引入模式语义之前完全一致。
//	managed —— 连接 ai-service：会话与模型调用都路由到远端
//	           POST /api/v2/ai/chat（SSE），主机资产来自 manage-service。
//	hybrid  —— 本地执行 + 远端上下文：本地模型/本地会话不变，叠加
//	           manage-service 主机资产只读工具作为诊断上下文。
//
// 模式只决定「会话存储、模型来源与可访问资源边界」三件事；确认管线、
// 沙箱门禁、SSRF 防护等安全基线在三种模式下完全一致（变更类动作未
// 审批不执行由既有 confirmation pipeline 强制，见 docs/modes.md）。
package mode

import (
	"fmt"
	"strings"
)

// Mode 运行模式枚举。
type Mode string

const (
	// ModeLocal 本地模式（默认）：独立运行，诊断本机，模型直连，本地会话。
	ModeLocal Mode = "local"
	// ModeManaged 托管模式：连接 ai-service，访问企业管控资源。
	ModeManaged Mode = "managed"
	// ModeHybrid 混合模式：本地执行与服务端编排协同（远端主机资产上下文 + 本地模型/会话）。
	ModeHybrid Mode = "hybrid"
)

// DefaultMode 是未显式配置时的模式（与既有行为兼容：local）。
const DefaultMode = ModeLocal

// ParseMode 解析模式字符串。接受 local/managed/hybrid（大小写不敏感，
// 允许前后空白）。空串返回 DefaultMode（local），与「隐式默认」兼容。
func ParseMode(s string) (Mode, error) {
	switch Mode(strings.ToLower(strings.TrimSpace(s))) {
	case "":
		return DefaultMode, nil
	case ModeLocal:
		return ModeLocal, nil
	case ModeManaged:
		return ModeManaged, nil
	case ModeHybrid:
		return ModeHybrid, nil
	default:
		return "", fmt.Errorf("无效的运行模式 %q（可选值: local, managed, hybrid）", s)
	}
}

// String 实现 fmt.Stringer。
func (m Mode) String() string { return string(m) }

// IsValid 报告 m 是否为合法模式值。
func (m Mode) IsValid() bool {
	switch m {
	case ModeLocal, ModeManaged, ModeHybrid:
		return true
	default:
		return false
	}
}

// UsesRemoteSessions 报告该模式是否把会话路由到 ai-service 远端。
// managed = 是；local / hybrid = 否（hybrid 明确保留本地会话）。
func (m Mode) UsesRemoteSessions() bool {
	return m == ModeManaged
}

// UsesRemoteModel 报告该模式的对话回合是否由 ai-service 服务端模型执行
// （本地 LLM 客户端不参与对话回合）。managed = 是；hybrid 本地模型执行，
// 但仍可能把远端主机资产上下文注入请求。
func (m Mode) UsesRemoteModel() bool {
	return m == ModeManaged
}

// UsesHostAssets 报告该模式是否注册 manage-service 主机资产只读工具
// （list_nodes / get_node / get_node_metrics_latest）。
// managed 与 hybrid 都启用；local 不注册、不出网。
func (m Mode) UsesHostAssets() bool {
	return m == ModeManaged || m == ModeHybrid
}

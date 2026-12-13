// host_assets.go —— manage-service 主机资产只读工具（issue #3）。
//
// managed / hybrid 模式下注册到工具注册表的三个只读诊断上下文工具：
//
//	list_nodes             按项目/集群/状态/关键字筛选目标节点
//	get_node               单节点资产详情
//	get_node_metrics_latest 单节点最新指标（现有端点不具备，显式降级说明）
//
// 风险分级：三者均为只读（不出网方向固定为配置的 manage-service，
// 经 SSRF 防护；不改任何远端状态），不进入 AlwaysConfirmTools——
// 与 read_file 等 neutral 只读工具同一确认口径。任何变更类动作
// （远程命令执行、配置下发）不在本文件实现，也永远不会绕过确认管线。
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/tuxbuddy/ai-agent/internal/mode"
)

// HostAssetClients 是主机资产工具的依赖集合。nil 字段 = 能力不可用，
// 工具不注册（而不是注册一个必然失败的空壳）。
type HostAssetClients struct {
	Manage *mode.ManageClient
}

// RegisterHostAssetTools 按模式注册主机资产只读工具。
// 返回实际注册的工具名列表，便于启动日志与测试断言。
func RegisterHostAssetTools(registry *Registry, clients *HostAssetClients) []string {
	if registry == nil || clients == nil || clients.Manage == nil {
		return nil
	}
	registered := []string{}
	registry.Register(ListNodesTool(clients.Manage))
	registered = append(registered, "list_nodes")
	registry.Register(GetNodeTool(clients.Manage))
	registered = append(registered, "get_node")
	registry.Register(GetNodeMetricsLatestTool(clients.Manage))
	registered = append(registered, "get_node_metrics_latest")
	return registered
}

// paramUint64 从工具参数提取非负整数（uint64）；缺失返回 0。
func paramUint64(params map[string]interface{}, key string) uint64 {
	v, ok := params[key]
	if !ok || v == nil {
		return 0
	}
	switch n := v.(type) {
	case float64:
		if n < 0 {
			return 0
		}
		return uint64(n)
	case string:
		parsed, err := strconv.ParseUint(n, 10, 64)
		if err != nil {
			return 0
		}
		return parsed
	default:
		return 0
	}
}

// paramString 从工具参数提取字符串。
func paramString(params map[string]interface{}, key string) string {
	if v, ok := params[key].(string); ok {
		return v
	}
	return ""
}

// paramInt 从工具参数提取整数。
func paramInt(params map[string]interface{}, key string) int {
	return int(paramUint64(params, key))
}

// ListNodesTool 构造 list_nodes 工具（只读）。
func ListNodesTool(manage *mode.ManageClient) *Tool {
	return &Tool{
		Name: "list_nodes",
		Description: "列出 manage-service 管控的主机资产（目标节点）。支持按项目 ID、集群 ID、状态与关键字筛选。" +
			"只读操作，返回节点清单（主机名/IP/OS/架构/在线状态等）。用于多主机诊断前圈定目标资源集合。",
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"project_id": map[string]interface{}{
					"type":        "integer",
					"description": "可选：按项目 ID 过滤（客户端侧过滤）。",
				},
				"cluster_id": map[string]interface{}{
					"type":        "integer",
					"description": "可选：按集群 ID 过滤（客户端侧过滤）。",
				},
				"status": map[string]interface{}{
					"type":        "string",
					"description": "可选：按节点状态过滤（服务端参数）。",
				},
				"keyword": map[string]interface{}{
					"type":        "string",
					"description": "可选：按主机名/IP 等关键字过滤（服务端参数）。",
				},
				"page": map[string]interface{}{
					"type":        "integer",
					"description": "可选：页码，默认 1。",
				},
				"page_size": map[string]interface{}{
					"type":        "integer",
					"description": "可选：每页数量，默认 50，最大 200。",
				},
			},
		},
		Handler: func(ctx context.Context, params map[string]interface{}) (string, error) {
			pageSize := paramInt(params, "page_size")
			if pageSize <= 0 {
				pageSize = 50
			}
			if pageSize > 200 {
				pageSize = 200
			}
			pageData, err := manage.ListNodes(ctx, mode.ListNodesParams{
				Page:      paramInt(params, "page"),
				PageSize:  pageSize,
				Status:    paramString(params, "status"),
				Keyword:   paramString(params, "keyword"),
				ProjectID: paramUint64(params, "project_id"),
				ClusterID: paramUint64(params, "cluster_id"),
			})
			if err != nil {
				return "", err
			}
			out, err := json.MarshalIndent(pageData, "", "  ")
			if err != nil {
				return "", err
			}
			return string(out), nil
		},
	}
}

// GetNodeTool 构造 get_node 工具（只读）。
func GetNodeTool(manage *mode.ManageClient) *Tool {
	return &Tool{
		Name: "get_node",
		Description: "查询单个主机资产（目标节点）的详情：OS/内核/架构、CPU/内存/磁盘容量、在线状态、资产编号、维护人等。" +
			"只读操作。需要数字节点 ID（可先经 list_nodes 获取）。",
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"agent_id": map[string]interface{}{
					"type":        "integer",
					"description": "节点数字 ID（manage-service 主键；经 list_nodes 获取）。",
				},
			},
			"required": []string{"agent_id"},
		},
		Handler: func(ctx context.Context, params map[string]interface{}) (string, error) {
			id := paramUint64(params, "agent_id")
			if id == 0 {
				return "", fmt.Errorf("agent_id 必须为正整数")
			}
			node, err := manage.GetNode(ctx, id)
			if err != nil {
				return "", err
			}
			out, err := json.MarshalIndent(node, "", "  ")
			if err != nil {
				return "", err
			}
			return string(out), nil
		},
	}
}

// GetNodeMetricsLatestTool 构造 get_node_metrics_latest 工具。
//
// 诚实降级：manage-service 现有 /api/v1 面没有指标 latest/query 端点
// （诊断指标接口由 manage-service#9 建设中）。本工具显式返回
// available=false 与静态资产上下文（容量/在线状态/最近心跳），
// 绝不伪造指标数据。待 #9 端点就绪后在此接入，工具契约不变。
func GetNodeMetricsLatestTool(manage *mode.ManageClient) *Tool {
	return &Tool{
		Name: "get_node_metrics_latest",
		Description: "获取单个节点的最新诊断指标（CPU/内存/磁盘使用率等）。当前 manage-service 指标接口尚未上线：" +
			"本工具返回节点静态资产上下文（容量、在线状态、最近心跳）并明确标记 metrics_available=false，不会伪造指标。" +
			"需要数字节点 ID（可先经 list_nodes 获取）。",
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"agent_id": map[string]interface{}{
					"type":        "integer",
					"description": "节点数字 ID（manage-service 主键；经 list_nodes 获取）。",
				},
			},
			"required": []string{"agent_id"},
		},
		Handler: func(ctx context.Context, params map[string]interface{}) (string, error) {
			id := paramUint64(params, "agent_id")
			if id == 0 {
				return "", fmt.Errorf("agent_id 必须为正整数")
			}
			node, err := manage.GetNode(ctx, id)
			if err != nil {
				return "", err
			}
			resp := struct {
				MetricsAvailable bool       `json:"metrics_available"`
				DeferredIssue    string     `json:"deferred_issue"`
				Reason           string     `json:"reason"`
				Node             *mode.Node `json:"node"`
				CollectedAt      string     `json:"collected_at"`
			}{
				MetricsAvailable: false,
				DeferredIssue:    "manage-service#9",
				Reason: "manage-service /api/v1 现有端点不含指标 latest/query；" +
					"运行时指标接入推迟到 manage-service#9 落地，此处仅提供静态资产上下文。",
				Node:        node,
				CollectedAt: time.Now().UTC().Format(time.RFC3339),
			}
			out, err := json.MarshalIndent(resp, "", "  ")
			if err != nil {
				return "", err
			}
			return string(out), nil
		},
	}
}

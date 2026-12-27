package mode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/tuxbuddy/ai-agent/internal/net/ssrfguard"
	"github.com/tuxbuddy/manage-service/sdk/inventory"
)

// ManageClient 是 manage-service 的主机资产客户端（issue #3）。
//
// 只覆盖 manage-service /api/v1 现有只读面（诊断上下文来源）：
//
//	GET /api/v1/agents            —— 项目与集群在统计、分页前过滤。
//	GET /api/v1/agents/:agent_id  —— 单节点详情（数字 ID）。
//
// 鉴权：Authorization: Bearer <token>，token 来自 config 提供的
// /api/v1/auth/login 颁发的 JWT 用户 token（客户端不做自动登录）。
// 出站统一经 internal/net/ssrfguard 防护。
type ManageClient struct {
	baseURL string
	token   string
	http    *http.Client
}

// NewManageClient 构造 manage-service 客户端（出站经 SSRF 防护）。
func NewManageClient(cfg ManageConfig, guard ssrfguard.Config) (*ManageClient, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("manage.base_url 未配置")
	}
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		return nil, fmt.Errorf("manage.base_url 必须以 http(s) 开头，当前 %q", cfg.BaseURL)
	}
	client := &http.Client{Timeout: TimeoutDuration(cfg.TimeoutSec)}
	ssrfguard.WrapHTTPClient(client, guard)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &ManageClient{baseURL: base, token: cfg.Token, http: client}, nil
}

// BaseURL 返回归一化后的服务地址（测试与日志用）。
func (c *ManageClient) BaseURL() string { return c.baseURL }

// Node 是 manage-service Agent（主机资产）的只读视图。
// JSON 标签对齐 gen/http/model/agent/agent.pb.go 的 `json` 标签；
// 仅取诊断上下文相关字段，未知字段忽略（前向兼容）。
type Node struct {
	ID            uint64 `json:"id" yaml:"id"`
	AgentUUID     string `json:"agent_uuid,omitempty" yaml:"agent_uuid,omitempty"`
	Hostname      string `json:"hostname,omitempty" yaml:"hostname,omitempty"`
	IP            string `json:"ip,omitempty" yaml:"ip,omitempty"`
	OSName        string `json:"os_name,omitempty" yaml:"os_name,omitempty"`
	OSFamily      string `json:"os_family,omitempty" yaml:"os_family,omitempty"`
	OSVersionID   string `json:"os_version_id,omitempty" yaml:"os_version_id,omitempty"`
	Arch          string `json:"arch,omitempty" yaml:"arch,omitempty"`
	AgentVersion  string `json:"agent_version,omitempty" yaml:"agent_version,omitempty"`
	Status        string `json:"status,omitempty" yaml:"status,omitempty"`
	Online        string `json:"online,omitempty" yaml:"online,omitempty"`
	LastSeenAt    int64  `json:"last_seen_at,omitempty" yaml:"last_seen_at,omitempty"`
	ProjectID     uint64 `json:"project_id,omitempty" yaml:"project_id,omitempty"`
	ClusterID     uint64 `json:"cluster_id,omitempty" yaml:"cluster_id,omitempty"`
	AssetID       string `json:"asset_id,omitempty" yaml:"asset_id,omitempty"`
	SN            string `json:"sn,omitempty" yaml:"sn,omitempty"`
	OSKernel      string `json:"os_kernel,omitempty" yaml:"os_kernel,omitempty"`
	ServerSubType string `json:"server_sub_type,omitempty" yaml:"server_sub_type,omitempty"`
	CPUCount      int32  `json:"cpu_count,omitempty" yaml:"cpu_count,omitempty"`
	MemoryKB      uint64 `json:"memory_kb,omitempty" yaml:"memory_kb,omitempty"`
	DiskKB        uint64 `json:"disk_kb,omitempty" yaml:"disk_kb,omitempty"`
	Maintainer    string `json:"maintainer,omitempty" yaml:"maintainer,omitempty"`
}

// ListNodesParams 节点列表筛选参数。
type ListNodesParams struct {
	// Page / PageSize 服务端分页（<=0 用默认 1 / 50）。
	Page     int `json:"page,omitempty" yaml:"page,omitempty"`
	PageSize int `json:"page_size,omitempty" yaml:"page_size,omitempty"`
	// Status 服务端过滤：agent 状态。
	Status string `json:"status,omitempty" yaml:"status,omitempty"`
	// Keyword 服务端关键字（主机名/IP 等）。
	Keyword string `json:"keyword,omitempty" yaml:"keyword,omitempty"`
	// 项目和集群筛选。0 表示不限，诊断上下文读取全部匹配节点。
	ProjectID uint64 `json:"project_id,omitempty" yaml:"project_id,omitempty"`
	ClusterID uint64 `json:"cluster_id,omitempty" yaml:"cluster_id,omitempty"`
}

// NodeListPage 分页结果。
type NodeListPage struct {
	Nodes    []Node `json:"nodes" yaml:"nodes"`
	Total    int64  `json:"total" yaml:"total"`
	Page     int    `json:"page" yaml:"page"`
	PageSize int    `json:"page_size" yaml:"page_size"`
	// Filtered 标记项目或集群筛选，Total 为匹配的总数。
	Filtered bool `json:"filtered,omitempty" yaml:"filtered,omitempty"`
}

// fetchInventory 保留出站防护与用户 JWT。SDK 仅生成固定资源路径。
func (c *ManageClient) fetchInventory(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return nil, err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("manage-service 节点请求失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("manage-service HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, inventory.MaxResponseBytes+1))
}

func (c *ManageClient) agents() inventory.Agents[Node] {
	return inventory.Agents[Node]{Fetch: c.fetchInventory, Identify: func(n Node) inventory.Identity {
		return inventory.Identity{ID: n.ID, ProjectID: n.ProjectID, ClusterID: n.ClusterID}
	}}
}

func (p ListNodesParams) query() inventory.Query {
	return inventory.Query{ProjectID: p.ProjectID, ClusterID: p.ClusterID, Page: p.Page, PageSize: p.PageSize, Keyword: p.Keyword, Status: p.Status}
}

// ListNodes 按项目、集群等筛选并返回服务端实际分页信息。
func (c *ManageClient) ListNodes(ctx context.Context, p ListNodesParams) (*NodeListPage, error) {
	out, err := c.agents().List(ctx, p.query())
	if err != nil {
		return nil, err
	}
	return &NodeListPage{Nodes: out.List, Total: out.Total, Page: out.Page, PageSize: out.PageSize, Filtered: p.ProjectID != 0 || p.ClusterID != 0}, nil
}

// GetNode 按数字 ID 读取并验证单个节点。
func (c *ManageClient) GetNode(ctx context.Context, agentID uint64) (*Node, error) {
	n, err := c.agents().Get(ctx, 0, agentID)
	if err != nil {
		return nil, err
	}
	return &n, nil
}

// DiagContext 汇总一批节点的诊断上下文（用于注入远端 chat 的 context 字段
// 与本地提示构建）。字段刻意保持只读、无凭据、无命令输出。
type DiagContext struct {
	// GeneratedAt 采集时间。
	GeneratedAt time.Time `json:"generated_at" yaml:"generated_at"`
	// ProjectID / ClusterID 采集口径（0 = 未按该维度过滤）。
	ProjectID uint64 `json:"project_id,omitempty" yaml:"project_id,omitempty"`
	ClusterID uint64 `json:"cluster_id,omitempty" yaml:"cluster_id,omitempty"`
	// Nodes 参与诊断的节点摘要（已裁剪到诊断最小字段集）。
	Nodes []NodeSummary `json:"nodes" yaml:"nodes"`
}

// NodeSummary 单节点诊断摘要（最小字段集）。
type NodeSummary struct {
	AgentUUID string `json:"agent_uuid,omitempty" yaml:"agent_uuid,omitempty"`
	Hostname  string `json:"hostname,omitempty" yaml:"hostname,omitempty"`
	IP        string `json:"ip,omitempty" yaml:"ip,omitempty"`
	OS        string `json:"os,omitempty" yaml:"os,omitempty"`
	Arch      string `json:"arch,omitempty" yaml:"arch,omitempty"`
	Status    string `json:"status,omitempty" yaml:"status,omitempty"`
	Online    string `json:"online,omitempty" yaml:"online,omitempty"`
}

// BuildDiagContext 按筛选参数拉取节点并裁剪为诊断摘要。
// 这是「拉取诊断上下文」的现有端点实现：数据全部来自 agent
// list/detail（管理面存量信息），不含运行时指标（defer manage-service#9）。
//
// 指定项目或集群时取全部匹配页。无筛选时只取指定页。
func (c *ManageClient) BuildDiagContext(ctx context.Context, p ListNodesParams) (*DiagContext, error) {
	var nodes []Node
	if p.ProjectID != 0 || p.ClusterID != 0 {
		var err error
		if nodes, err = c.agents().All(ctx, p.query()); err != nil {
			return nil, err
		}
	} else {
		pageData, err := c.ListNodes(ctx, p)
		if err != nil {
			return nil, err
		}
		nodes = pageData.Nodes
	}
	dc := &DiagContext{
		GeneratedAt: time.Now(),
		ProjectID:   p.ProjectID,
		ClusterID:   p.ClusterID,
		Nodes:       make([]NodeSummary, 0, len(nodes)),
	}
	for _, n := range nodes {
		os := n.OSName
		if n.OSVersionID != "" {
			os += " " + n.OSVersionID
		}
		dc.Nodes = append(dc.Nodes, NodeSummary{
			AgentUUID: n.AgentUUID,
			Hostname:  n.Hostname,
			IP:        n.IP,
			OS:        os,
			Arch:      n.Arch,
			Status:    n.Status,
			Online:    n.Online,
		})
	}
	return dc, nil
}

// MarshalDiagContextJSON 把诊断上下文序列化为可注入 chat context 的 JSON。
func MarshalDiagContextJSON(dc *DiagContext) (string, error) {
	if dc == nil {
		return "", fmt.Errorf("诊断上下文为空")
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(dc); err != nil {
		return "", err
	}
	return strings.TrimRight(buf.String(), "\n"), nil
}

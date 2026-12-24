package mode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tuxbuddy/ai-agent/internal/net/ssrfguard"
)

// ManageClient 是 manage-service 的主机资产客户端（issue #3）。
//
// 只覆盖 manage-service /api/v1 现有只读面（诊断上下文来源）：
//
//	GET /api/v1/agents            —— 节点（主机资产）列表，服务端支持
//	                                 page/page_size/status/keyword；
//	                                 project_id / cluster_id 过滤为客户端侧
//	                                 实现（服务端 ListAgentsReq 暂无这两个
//	                                 查询参数，待 manage-service#9 一并补齐）；
//	                                 过滤场景先拉全量再过滤后分页（issue #13）。
//	GET /api/v1/agents/:agent_id  —— 单节点详情（数字 ID）。
//
// 明确不做（defer 到 manage-service#9 落地后接入）：指标 latest/query、
// 标签筛选、按 project/cluster 的服务端分面统计。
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
	// ProjectID / ClusterID 客户端侧过滤（服务端暂不支持，见类型注释）。
	// 设置后 ListNodes 先逐页拉全量、过滤、再按 page/page_size 切片返回
	// （issue #13）；BuildDiagContext 则返回全部匹配节点。
	// 0 = 不过滤。
	ProjectID uint64 `json:"project_id,omitempty" yaml:"project_id,omitempty"`
	ClusterID uint64 `json:"cluster_id,omitempty" yaml:"cluster_id,omitempty"`
}

// NodeListPage 分页结果。
type NodeListPage struct {
	Nodes    []Node `json:"nodes" yaml:"nodes"`
	Total    int64  `json:"total" yaml:"total"`
	Page     int    `json:"page" yaml:"page"`
	PageSize int    `json:"page_size" yaml:"page_size"`
	// Filtered 为 true 表示本次结果经历了客户端侧 project/cluster 过滤
	// （服务端暂不支持这两个查询参数，见 ListNodes）；此时 Total 为过滤
	// 后的匹配总数而非服务端总数（issue #13）。
	Filtered bool `json:"filtered,omitempty" yaml:"filtered,omitempty"`
}

// manageEnvelope 对齐 manage-service 统一信封 {"code":0,"message":"","data":...}。
type manageEnvelope struct {
	Code    int             `json:"code" yaml:"code"`
	Message string          `json:"message" yaml:"message"`
	Data    json.RawMessage `json:"data,omitempty" yaml:"data,omitempty"`
}

// newManageRequest 组装带鉴权头的请求。
func (c *ManageClient) newManageRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return nil, err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	return req, nil
}

// decodeManageEnvelope 解包 manage-service 信封；code != 0 视为业务错误。
func decodeManageEnvelope(resp *http.Response, wOut any) error {
	defer func() { _, _ = io.Copy(io.Discard, resp.Body); _ = resp.Body.Close() }()
	var env manageEnvelope
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return fmt.Errorf("manage-service 响应解析失败(HTTP %d): %w", resp.StatusCode, err)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("manage-service HTTP %d code=%d message=%s", resp.StatusCode, env.Code, env.Message)
	}
	if env.Code != 0 {
		return fmt.Errorf("manage-service 业务错误 code=%d message=%s", env.Code, env.Message)
	}
	if wOut != nil && len(env.Data) > 0 {
		if err := json.Unmarshal(env.Data, wOut); err != nil {
			return fmt.Errorf("manage-service data 字段解析失败: %w", err)
		}
	}
	return nil
}

// ListNodes 拉取节点列表并按 ProjectID/ClusterID 客户端侧过滤。
//
// 分页语义（issue #13）：project/cluster 过滤为客户端侧实现（服务端
// ListAgentsReq 暂无这两个查询参数，待 manage-service#9 一并补齐），
// 为避免「服务端先分页、过滤丢页」的缺漏，过滤场景先逐页拉全量、
// 过滤后再按 page/page_size 切片返回：
//
//	Filtered = true，Total = 过滤后的匹配总数（不是服务端总数）；
//	Page/PageSize = 归一化后的请求分页参数。
//
// 未设置 project/cluster 时保持单次服务端请求语义。
func (c *ManageClient) ListNodes(ctx context.Context, p ListNodesParams) (*NodeListPage, error) {
	page := p.Page
	if page <= 0 {
		page = 1
	}
	pageSize := p.PageSize
	if pageSize <= 0 {
		pageSize = 50
	}

	if p.ProjectID != 0 || p.ClusterID != 0 {
		matched, err := c.listNodesFilteredAll(ctx, p)
		if err != nil {
			return nil, err
		}
		// 先过滤后分页：对过滤后的全集按请求页切片。
		start := (page - 1) * pageSize
		if start > len(matched) {
			start = len(matched)
		}
		end := start + pageSize
		if end > len(matched) {
			end = len(matched)
		}
		return &NodeListPage{
			Nodes:    matched[start:end],
			Total:    int64(len(matched)),
			Page:     page,
			PageSize: pageSize,
			Filtered: true,
		}, nil
	}

	out, err := c.listNodesServerPage(ctx, page, pageSize, p.Status, p.Keyword)
	if err != nil {
		return nil, err
	}
	return &NodeListPage{Nodes: out.List, Total: out.Total, Page: page, PageSize: pageSize}, nil
}

// maxFilterFetchPages 是客户端过滤场景逐页拉全量的页数上限（防御服务端
// total 异常或死循环；200 页 × 默认 50 条 = 1 万节点，远超单项目/集群规模）。
const maxFilterFetchPages = 200

// listNodesFilteredAll 逐页拉取服务端列表并按 ProjectID/ClusterID 过滤，
// 返回过滤后的全部匹配节点。用于「先过滤后分页」（issue #13）：服务端
// 暂不支持 project_id/cluster_id 查询参数，只能拉全量后客户端过滤。
// 终止条件：拉满服务端 total、当前页为空、当前页不满一页（分页尽头）
// 或达到页数上限。
func (c *ManageClient) listNodesFilteredAll(ctx context.Context, p ListNodesParams) ([]Node, error) {
	pageSize := p.PageSize
	if pageSize <= 0 {
		pageSize = 50
	}

	matched := make([]Node, 0, pageSize)
	var fetched int64
	for page := 1; page <= maxFilterFetchPages; page++ {
		out, err := c.listNodesServerPage(ctx, page, pageSize, p.Status, p.Keyword)
		if err != nil {
			return nil, err
		}
		for _, n := range out.List {
			if p.ProjectID != 0 && n.ProjectID != p.ProjectID {
				continue
			}
			if p.ClusterID != 0 && n.ClusterID != p.ClusterID {
				continue
			}
			matched = append(matched, n)
		}
		fetched += int64(len(out.List))
		// 空页或不满一页 → 分页尽头。
		if len(out.List) == 0 || int64(len(out.List)) < int64(pageSize) {
			break
		}
		// 拉满服务端 total → 数据齐了（total 异常偏大时由页数上限兜底）。
		if out.Total > 0 && fetched >= out.Total {
			break
		}
	}
	return matched, nil
}

// agentsPage 是 /api/v1/agents 列表端点的 data 载荷。
type agentsPage struct {
	List     []Node `json:"list" yaml:"list"`
	Total    int64  `json:"total" yaml:"total"`
	Page     int    `json:"page" yaml:"page"`
	PageSize int    `json:"page_size" yaml:"page_size"`
}

// listNodesServerPage 请求服务端单页节点列表（status/keyword 为服务端参数）。
func (c *ManageClient) listNodesServerPage(ctx context.Context, page, pageSize int, status, keyword string) (agentsPage, error) {
	q := fmt.Sprintf("/api/v1/agents?page=%d&page_size=%d", page, pageSize)
	if status != "" {
		q += "&status=" + urlQueryEscape(status)
	}
	if keyword != "" {
		q += "&keyword=" + urlQueryEscape(keyword)
	}

	req, err := c.newManageRequest(ctx, http.MethodGet, q, nil)
	if err != nil {
		return agentsPage{}, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return agentsPage{}, fmt.Errorf("manage-service 节点列表请求失败: %w", err)
	}
	var out agentsPage
	if err := decodeManageEnvelope(resp, &out); err != nil {
		return agentsPage{}, err
	}
	return out, nil
}

// GetNode 按 ID 拉取单节点详情（GET /api/v1/agents/:agent_id）。
// agentID 为数字 ID（manage-service 路由参数 :agent_id 为数字主键）。
func (c *ManageClient) GetNode(ctx context.Context, agentID uint64) (*Node, error) {
	if agentID == 0 {
		return nil, fmt.Errorf("agent_id 不能为空")
	}
	req, err := c.newManageRequest(ctx, http.MethodGet, "/api/v1/agents/"+strconv.FormatUint(agentID, 10), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("manage-service 节点详情请求失败: %w", err)
	}
	var out struct {
		Agent Node `json:"agent" yaml:"agent"`
	}
	if err := decodeManageEnvelope(resp, &out); err != nil {
		return nil, err
	}
	return &out.Agent, nil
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
// 分页语义（issue #13）：设置了 ProjectID/ClusterID 时逐页拉全量匹配节点
// （服务端暂不支持这两个过滤参数，单页会漏掉其他页里的匹配节点）；
// 未设置时保持单页语义（page/page_size 原样生效）。
func (c *ManageClient) BuildDiagContext(ctx context.Context, p ListNodesParams) (*DiagContext, error) {
	var nodes []Node
	if p.ProjectID != 0 || p.ClusterID != 0 {
		var err error
		if nodes, err = c.listNodesFilteredAll(ctx, p); err != nil {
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

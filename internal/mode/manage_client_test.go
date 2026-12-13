package mode

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tuxbuddy/ai-agent/internal/net/ssrfguard"
)

// newManageTestServer 起一个对齐 manage-service /api/v1 信封与路由形态的
// httptest 服务。agents 为可变列表（测试内联定义）。
func newManageTestServer(t *testing.T, wantAuth string, agents []Node) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if wantAuth != "" && r.Header.Get("Authorization") != "Bearer "+wantAuth {
			t.Errorf("Authorization = %q，期望 Bearer %s", r.Header.Get("Authorization"), wantAuth)
		}
		switch {
		case r.URL.Path == "/api/v1/agents" && r.Method == http.MethodGet:
			// 服务端分页 + status/keyword 过滤（对齐 ListAgentsReq）。
			keyword := r.URL.Query().Get("keyword")
			filtered := make([]Node, 0, len(agents))
			for _, a := range agents {
				if keyword != "" && !strings.Contains(a.Hostname, keyword) {
					continue
				}
				filtered = append(filtered, a)
			}
			// 简化分页：page/page_size 直接切片。
			fmt.Fprintf(w, `{"code":0,"message":"ok","data":{"list":[`)
			for i, a := range filtered {
				if i > 0 {
					fmt.Fprint(w, ",")
				}
				b, _ := json.Marshal(a)
				_, _ = w.Write(b)
			}
			fmt.Fprintf(w, `],"total":%d,"page":%s,"page_size":%s}}`,
				len(filtered), r.URL.Query().Get("page"), r.URL.Query().Get("page_size"))
		case strings.HasPrefix(r.URL.Path, "/api/v1/agents/") && r.Method == http.MethodGet:
			var id uint64
			_, _ = fmt.Sscanf(r.URL.Path, "/api/v1/agents/%d", &id)
			for _, a := range agents {
				if a.ID == id {
					b, _ := json.Marshal(map[string]any{"agent": a})
					fmt.Fprintf(w, `{"code":0,"message":"ok","data":%s}`, b)
					return
				}
			}
			fmt.Fprintf(w, `{"code":404,"message":"agent not found"}`)
		default:
			t.Errorf("意外请求: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func sampleAgents() []Node {
	return []Node{
		{ID: 1, AgentUUID: "u1", Hostname: "web-01", IP: "10.1.1.1", OSName: "Ubuntu", OSVersionID: "22.04",
			Arch: "amd64", Status: "active", Online: "true", ProjectID: 100, ClusterID: 10, CPUCount: 8, MemoryKB: 16 << 10},
		{ID: 2, AgentUUID: "u2", Hostname: "db-01", IP: "10.1.1.2", OSName: "CentOS", OSVersionID: "8",
			Arch: "amd64", Status: "active", Online: "false", ProjectID: 100, ClusterID: 11},
		{ID: 3, AgentUUID: "u3", Hostname: "cache-01", IP: "10.1.1.3", OSName: "Ubuntu", OSVersionID: "24.04",
			Arch: "arm64", Status: "active", Online: "true", ProjectID: 200, ClusterID: 10},
	}
}

func TestListNodes(t *testing.T) {
	srv := newManageTestServer(t, "mtok", sampleAgents())
	defer srv.Close()

	client, err := NewManageClient(ManageConfig{BaseURL: srv.URL, Token: "mtok"}, testGuard())
	if err != nil {
		t.Fatalf("NewManageClient: %v", err)
	}
	page, err := client.ListNodes(context.Background(), ListNodesParams{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("ListNodes: %v", err)
	}
	if len(page.Nodes) != 3 || page.Total != 3 {
		t.Errorf("全量列表 = %+v", page)
	}

	// 项目过滤（客户端侧）：只留 project_id=100 的 web-01 / db-01。
	page, err = client.ListNodes(context.Background(), ListNodesParams{PageSize: 10, ProjectID: 100})
	if err != nil {
		t.Fatalf("ListNodes(project): %v", err)
	}
	if len(page.Nodes) != 2 || page.Nodes[0].Hostname != "web-01" || page.Nodes[1].Hostname != "db-01" {
		t.Errorf("项目过滤结果 = %+v", page.Nodes)
	}

	// 项目 + 集群复合过滤：project=100 & cluster=11 → db-01。
	page, err = client.ListNodes(context.Background(), ListNodesParams{PageSize: 10, ProjectID: 100, ClusterID: 11})
	if err != nil {
		t.Fatalf("ListNodes(project+cluster): %v", err)
	}
	if len(page.Nodes) != 1 || page.Nodes[0].Hostname != "db-01" {
		t.Errorf("复合过滤结果 = %+v", page.Nodes)
	}

	// 关键字过滤（服务端参数）+ keyword=web → web-01。
	page, err = client.ListNodes(context.Background(), ListNodesParams{PageSize: 10, Keyword: "web"})
	if err != nil {
		t.Fatalf("ListNodes(keyword): %v", err)
	}
	if len(page.Nodes) != 1 || page.Nodes[0].Hostname != "web-01" {
		t.Errorf("关键字过滤结果 = %+v", page.Nodes)
	}
}

func TestListNodesAuthError(t *testing.T) {
	// token 缺失/错误 → manage-service 侧 401（信封 code!=0 透传为错误）。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"code":401,"message":"login required"}`)
			return
		}
		fmt.Fprint(w, `{"code":0,"message":"ok","data":{"list":[],"total":0,"page":1,"page_size":50}}`)
	}))
	defer srv.Close()

	client, _ := NewManageClient(ManageConfig{BaseURL: srv.URL}, testGuard())
	if _, err := client.ListNodes(context.Background(), ListNodesParams{}); err == nil {
		t.Fatal("未鉴权应报错")
	}
}

func TestGetNode(t *testing.T) {
	srv := newManageTestServer(t, "", sampleAgents())
	defer srv.Close()
	client, _ := NewManageClient(ManageConfig{BaseURL: srv.URL}, testGuard())

	node, err := client.GetNode(context.Background(), 2)
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}
	if node.Hostname != "db-01" || node.ClusterID != 11 || node.Online != "false" {
		t.Errorf("GetNode = %+v", node)
	}
	if _, err := client.GetNode(context.Background(), 0); err == nil {
		t.Error("agent_id=0 应报错")
	}
}

func TestBuildDiagContext(t *testing.T) {
	srv := newManageTestServer(t, "", sampleAgents())
	defer srv.Close()
	client, _ := NewManageClient(ManageConfig{BaseURL: srv.URL}, testGuard())

	dc, err := client.BuildDiagContext(context.Background(), ListNodesParams{PageSize: 10, ProjectID: 200})
	if err != nil {
		t.Fatalf("BuildDiagContext: %v", err)
	}
	if len(dc.Nodes) != 1 || dc.Nodes[0].Hostname != "cache-01" {
		t.Fatalf("诊断上下文 = %+v", dc)
	}
	// OS 名与版本拼接。
	if dc.Nodes[0].OS != "Ubuntu 24.04" {
		t.Errorf("OS = %q，期望 \"Ubuntu 24.04\"", dc.Nodes[0].OS)
	}
	// 序列化可注入 chat context（合法 JSON 且含节点）。
	s, err := MarshalDiagContextJSON(dc)
	if err != nil {
		t.Fatalf("MarshalDiagContextJSON: %v", err)
	}
	var probe struct {
		Nodes []NodeSummary `json:"nodes"`
	}
	if err := json.Unmarshal([]byte(s), &probe); err != nil {
		t.Fatalf("注入 JSON 非法: %v (%s)", err, s)
	}
	if len(probe.Nodes) != 1 {
		t.Errorf("注入 JSON 节点数 = %d", len(probe.Nodes))
	}
}

func TestNewManageClientValidation(t *testing.T) {
	if _, err := NewManageClient(ManageConfig{}, testGuard()); err == nil {
		t.Error("空 base_url 应报错")
	}
	if _, err := NewManageClient(ManageConfig{BaseURL: "file:///etc"}, testGuard()); err == nil {
		t.Error("非 http(s) base_url 应报错")
	}
}

func TestManageClientSSRFBlocked(t *testing.T) {
	// 私网字面 IP + 默认护栏（禁私网）→ 拨号层拒绝（DNS 解析复检防 rebinding）。
	client, err := NewManageClient(ManageConfig{BaseURL: "http://172.16.0.9:8081", TimeoutSec: 1},
		ssrfguard.DefaultConfig())
	if err != nil {
		t.Fatalf("NewManageClient: %v", err)
	}
	_, err = client.ListNodes(context.Background(), ListNodesParams{})
	if err == nil {
		t.Fatal("私网目标应被 SSRF 护栏拒绝")
	}
}

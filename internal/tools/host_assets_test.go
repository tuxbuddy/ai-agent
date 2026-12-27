package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tuxbuddy/ai-agent/internal/mode"
	"github.com/tuxbuddy/ai-agent/internal/net/ssrfguard"
)

// newHostAssetsRegistry 构造挂了 manage-service httptest 假服务的注册表，
// 返回注册表与服务地址（供断言请求路径/鉴权）。
func newHostAssetsRegistry(t *testing.T, authZ string) (*Registry, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if authZ != "" && r.Header.Get("Authorization") != "Bearer "+authZ {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		all := []map[string]any{
			{"id": 1, "agent_uuid": "u1", "hostname": "web-01", "ip": "10.1.1.1", "os_name": "Ubuntu",
				"os_version_id": "22.04", "arch": "amd64", "status": "active", "online": "true",
				"project_id": 100, "cluster_id": 10, "cpu_count": 8, "memory_kb": 16777216},
			{"id": 2, "agent_uuid": "u2", "hostname": "db-01", "ip": "10.1.1.2", "os_name": "CentOS",
				"os_version_id": "8", "arch": "amd64", "status": "active", "online": "false",
				"project_id": 100, "cluster_id": 11},
		}
		switch {
		case r.URL.Path == "/api/v1/agents":
			// 服务端只实现 keyword 过滤（对齐 ListAgentsReq）。
			keyword := r.URL.Query().Get("keyword")
			list := make([]map[string]any, 0, len(all))
			for _, a := range all {
				if keyword != "" && !strings.Contains(a["hostname"].(string), keyword) {
					continue
				}
				list = append(list, a)
			}
			b, _ := json.Marshal(list)
			fmt.Fprintf(w, `{"code":0,"message":"ok","data":{"list":%s,"total":%d,"page":1,"page_size":%s}}`, b, len(list), r.URL.Query().Get("page_size"))
		case r.URL.Path == "/api/v1/agents/1":
			fmt.Fprintf(w, `{"code":0,"message":"ok","data":{"agent":{"id":1,"agent_uuid":"u1","hostname":"web-01",
				"os_kernel":"5.15.0","cpu_count":8,"memory_kb":16777216,"disk_kb":209715200,"maintainer":"ops"}}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"code":404,"message":"not found"}`)
		}
	}))
	t.Cleanup(srv.Close)

	manage, err := mode.NewManageClient(mode.ManageConfig{BaseURL: srv.URL, Token: authZ}, ssrfguard.DefaultConfig())
	if err != nil {
		t.Fatalf("NewManageClient: %v", err)
	}
	registry := NewRegistry()
	RegisterHostAssetTools(registry, &HostAssetClients{Manage: manage})
	return registry, srv
}

func TestRegisterHostAssetTools(t *testing.T) {
	registry, _ := newHostAssetsRegistry(t, "tok")
	names := []string{"list_nodes", "get_node", "get_node_metrics_latest"}
	for _, n := range names {
		if _, ok := registry.Get(n); !ok {
			t.Errorf("工具 %s 未注册", n)
		}
	}
	// 未接 manage 客户端时：不注册空壳工具，返回 nil。
	empty := NewRegistry()
	if got := RegisterHostAssetTools(empty, &HostAssetClients{}); got != nil {
		t.Errorf("无 manage 客户端应返回 nil，得到 %v", got)
	}
	if got := RegisterHostAssetTools(empty, nil); got != nil {
		t.Errorf("nil clients 应返回 nil，得到 %v", got)
	}
}

func TestListNodesTool(t *testing.T) {
	registry, _ := newHostAssetsRegistry(t, "tok")
	tool, _ := registry.Get("list_nodes")

	out, err := tool.Handler(context.Background(), map[string]interface{}{
		"project_id": float64(100),
	})
	if err != nil {
		t.Fatalf("list_nodes: %v", err)
	}
	var page struct {
		Nodes []map[string]any `json:"nodes"`
		Total int64            `json:"total"`
	}
	if err := json.Unmarshal([]byte(out), &page); err != nil {
		t.Fatalf("输出非法 JSON: %v", err)
	}
	if len(page.Nodes) != 2 || page.Nodes[0]["hostname"] != "web-01" {
		t.Errorf("list_nodes 输出 = %s", out)
	}
}

func TestListNodesToolFilters(t *testing.T) {
	registry, _ := newHostAssetsRegistry(t, "")
	tool, _ := registry.Get("list_nodes")

	// keyword=web（服务端参数透传）→ 只剩 web-01。
	out, err := tool.Handler(context.Background(), map[string]interface{}{"keyword": "web"})
	if err != nil {
		t.Fatalf("list_nodes(keyword): %v", err)
	}
	if !strings.Contains(out, "web-01") || strings.Contains(out, "db-01") {
		t.Errorf("keyword 过滤输出 = %s", out)
	}

	// cluster_id=11（客户端侧过滤）→ 只剩 db-01。
	out, err = tool.Handler(context.Background(), map[string]interface{}{"cluster_id": float64(11)})
	if err != nil {
		t.Fatalf("list_nodes(cluster): %v", err)
	}
	if !strings.Contains(out, "db-01") || strings.Contains(out, "web-01") {
		t.Errorf("cluster 过滤输出 = %s", out)
	}
}

func TestGetNodeTool(t *testing.T) {
	registry, _ := newHostAssetsRegistry(t, "")
	tool, _ := registry.Get("get_node")

	out, err := tool.Handler(context.Background(), map[string]interface{}{"agent_id": float64(1)})
	if err != nil {
		t.Fatalf("get_node: %v", err)
	}
	if !strings.Contains(out, "web-01") || !strings.Contains(out, "5.15.0") {
		t.Errorf("get_node 输出 = %s", out)
	}
	if _, err := tool.Handler(context.Background(), map[string]interface{}{}); err == nil {
		t.Error("缺 agent_id 应报错")
	}
}

func TestGetNodeMetricsLatestToolHonestDeferral(t *testing.T) {
	// 诚实降级：manage-service 指标端点未上线（#9），工具必须显式标记
	// metrics_available=false 且不伪造任何指标数值。
	registry, _ := newHostAssetsRegistry(t, "")
	tool, _ := registry.Get("get_node_metrics_latest")

	out, err := tool.Handler(context.Background(), map[string]interface{}{"agent_id": float64(1)})
	if err != nil {
		t.Fatalf("get_node_metrics_latest: %v", err)
	}
	var resp struct {
		MetricsAvailable bool           `json:"metrics_available"`
		DeferredIssue    string         `json:"deferred_issue"`
		Node             map[string]any `json:"node"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("输出非法 JSON: %v", err)
	}
	if resp.MetricsAvailable {
		t.Error("指标端点未上线时不得声称 metrics_available=true")
	}
	if resp.DeferredIssue != "manage-service#9" {
		t.Errorf("deferred_issue = %q，期望 manage-service#9", resp.DeferredIssue)
	}
	if resp.Node["hostname"] != "web-01" {
		t.Errorf("应附带静态资产上下文，得到 %v", resp.Node)
	}
}

func TestHostAssetToolsAreReadOnlyClassification(t *testing.T) {
	// 风险分级断言：三个主机资产工具都是只读——不得进入 AlwaysConfirmTools
	// （与 read_file 同为 neutral，不需要确认），任何变更类工具仍需确认。
	policy := DefaultConfirmationPolicy()
	for _, name := range []string{"list_nodes", "get_node", "get_node_metrics_latest"} {
		if policy.NeedsConfirmationForNonBash(name, "") {
			t.Errorf("只读工具 %s 不应要求确认", name)
		}
	}
	if !policy.NeedsConfirmationForNonBash("write_file", "/tmp/x") {
		t.Error("变更类工具 write_file 必须要求确认（同管线、同策略）")
	}
	// 把 host 工具挂进 always-confirm 也必须被策略尊重（反向防御测试：
	// 证明策略对工具名的判断是显式集合驱动，而不是隐式放行一切）。
	policy.AlwaysConfirmTools["list_nodes"] = true
	if !policy.NeedsConfirmationForNonBash("list_nodes", "") {
		t.Error("显式标记 AlwaysConfirm 的工具必须要求确认")
	}
}

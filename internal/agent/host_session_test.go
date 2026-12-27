package agent

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tuxbuddy/ai-agent/internal/config"
	"github.com/tuxbuddy/ai-agent/internal/mode"
	"github.com/tuxbuddy/ai-agent/internal/tools"
)

func TestPersonalSessionsStaySeparate(t *testing.T) {
	t.Setenv("MANAGE_SERVICE_BASE_URL", "")
	t.Setenv("MANAGE_SERVICE_TOKEN", "")
	t.Setenv("AI_AGENT_MODE", "hybrid")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/agents" || r.Method != "GET" || r.URL.Query().Get("project_id") != "7" || r.URL.Query().Get("cluster_id") != "8" || r.Header.Get("X-API-Key") != "" {
			t.Error("unexpected inventory request")
			w.WriteHeader(400)
			return
		}
		ids := map[string]int{"Bearer personal-a": 1, "Bearer personal-b": 2}
		id, ok := ids[r.Header.Get("Authorization")]
		if !ok {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"code":0,"data":{"page":1,"page_size":50,"total":1,"list":[{"id":%d,"hostname":"node","project_id":7,"cluster_id":8}]}}`, id)
	}))
	defer srv.Close()
	cfg := config.DefaultConfig()
	cfg.Mode = &mode.Config{Name: "hybrid", Manage: mode.ManageConfig{BaseURL: srv.URL}}
	var sessions []*SmartOpsAgent
	for _, token := range []string{"personal-a", "personal-b", "expired"} {
		client, err := mode.NewManageClient(mode.ManageConfig{BaseURL: srv.URL, Token: token}, config.BuildSSRFGuardConfig(cfg.Security))
		if err != nil {
			t.Fatal(err)
		}
		reg := tools.NewRegistry()
		rt := initModeRuntime(&initContext{manageSession: client}, cfg, reg)
		if _, ok := reg.Get("list_nodes"); !ok || rt.manage != client || rt.res.Manage.Token != "" || cfg.Mode.Manage.Token != "" {
			t.Fatal("auth leaked into settings or host tools missing")
		}
		sessions = append(sessions, &SmartOpsAgent{mode: rt})
	}
	p := mode.ListNodesParams{ProjectID: 7, ClusterID: 8, Page: 1, PageSize: 50}
	for _, idx := range []int{1, 0, 1, 2, 0} {
		result, err := sessions[idx].HostPage(context.Background(), p)
		if idx == 2 {
			if err == nil || result != nil {
				t.Fatal("expired identity accepted")
			}
			continue
		}
		if err != nil || result.Total != 1 || len(result.Nodes) != 1 || result.Nodes[0].ID != uint64(idx+1) {
			t.Fatalf("incorrect personal result: %v", err)
		}
	}
	cfg.Mode.Manage.BaseURL = "https://different.example"
	rt := initModeRuntime(&initContext{manageSession: sessions[0].mode.manage}, cfg, tools.NewRegistry())
	if rt.manage != nil {
		t.Fatal("session reused for a different endpoint")
	}
	var absent *SmartOpsAgent
	if _, err := absent.HostPage(context.Background(), p); err == nil {
		t.Fatal("missing client")
	}
}

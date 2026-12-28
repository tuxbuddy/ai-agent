package mode

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// An interactive session receives its own personal token. Switching users or
// losing access must not reuse a previous inventory or start a login flow.
func TestPersonalInventorySwitchAndRevocation(t *testing.T) {
	var calls atomic.Int32
	var denied atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/agents" || r.Header.Get("X-API-Key") != "" || r.Header.Get("Cookie") != "" {
			t.Error("unexpected request outside personal inventory")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var rows []Node
		switch r.Header.Get("Authorization") {
		case "Bearer sample-a":
			if denied.Load() {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			rows = sampleAgents()[:2]
		case "Bearer sample-b":
			rows = sampleAgents()[2:]
		default:
			t.Error("no personal bearer token")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if err := json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"list": rows, "total": len(rows), "page": 1, "page_size": 50}}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	newClient := func(token string) *ManageClient {
		t.Helper()
		c, err := NewManageClient(ManageConfig{BaseURL: server.URL, Token: token}, testGuard())
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	a, b := newClient("sample-a"), newClient("sample-b")
	query := ListNodesParams{Page: 1, PageSize: 50}
	check := func(c *ManageClient, wantProject uint64, want int) {
		t.Helper()
		page, err := c.ListNodes(t.Context(), query)
		if err != nil || page.Total != int64(want) || len(page.Nodes) != want {
			t.Fatalf("unexpected inventory, want %d nodes: %v", want, err)
		}
		for _, node := range page.Nodes {
			if node.ProjectID != wantProject {
				t.Fatalf("unexpected project %d", node.ProjectID)
			}
		}
	}
	check(a, 100, 2)
	check(b, 200, 1)
	denied.Store(true)
	if page, err := a.ListNodes(t.Context(), query); err == nil || page != nil {
		t.Fatal("revoked session retained a result")
	}
	check(b, 200, 1)
	check(newClient("sample-b"), 200, 1)
	if calls.Load() != 5 {
		t.Fatalf("wanted one read per request, got %d", calls.Load())
	}
}

func TestPersonalInventoryStopsOnCancel(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)
	c, err := NewManageClient(ManageConfig{BaseURL: srv.URL, Token: "test-personal"}, testGuard())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan bool, 1)
	go func() {
		p, e := c.ListNodes(ctx, ListNodesParams{Page: 1, PageSize: 50})
		done <- p == nil && e != nil
	}()
	select {
	case <-started:
		cancel()
	case <-time.After(5 * time.Second):
		t.Fatal("request did not start")
	}
	select {
	case clean := <-done:
		if !clean || calls.Load() != 1 {
			t.Fatalf("cancel exposed a result or repeated inventory: %d calls", calls.Load())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("client did not observe cancellation")
	}
}

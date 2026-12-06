package http

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/grunclepug/metrix/internal/db"
	"github.com/grunclepug/metrix/internal/model"
	"github.com/grunclepug/metrix/internal/provider"
)

func newTestServer(t *testing.T) (*Server, *db.Store) {
	t.Helper()
	store, err := db.New(filepath.Join(t.TempDir(), "metrix.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	reg := provider.NewRegistry()
	t.Cleanup(func() {
		reg.Close()
		if err := store.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	s, err := NewServer(store, reg, true)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	return s, store
}

func do(t *testing.T, s *Server, req *http.Request) (*http.Response, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	res := rec.Result()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res, string(body)
}

func TestRenderFullPageOrMainContent(t *testing.T) {
	s, _ := newTestServer(t)

	tests := []struct {
		name     string
		headers  map[string]string
		wantFull bool
	}{
		{"plain request", nil, true},
		{"boosted request targets body", map[string]string{"HX-Request": "true", "HX-Target": "body"}, true},
		{"htmx 4 main-content target", map[string]string{"HX-Request": "true", "HX-Target": "main#main-content"}, false},
		{"target without HX-Request", map[string]string{"HX-Target": "main#main-content"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/datasources", nil)
			for k, v := range tt.headers {
				req.Header.Set(k, v)
			}
			res, body := do(t, s, req)
			if res.StatusCode != http.StatusOK {
				t.Fatalf("status %d: %s", res.StatusCode, body)
			}
			if got := strings.Contains(body, "<!DOCTYPE html>"); got != tt.wantFull {
				t.Errorf("full page = %v, want %v", got, tt.wantFull)
			}
			if vary := res.Header.Get("Vary"); !strings.Contains(vary, "HX-Target") {
				t.Errorf("Vary = %q, want it to include HX-Target", vary)
			}
		})
	}
}

func TestBaseLayoutUsesHtmx4(t *testing.T) {
	s, _ := newTestServer(t)
	_, body := do(t, s, httptest.NewRequest(http.MethodGet, "/", nil))
	for _, want := range []string{
		`hx-boost:inherited="true"`,
		`<meta name="htmx-config" content='{"noSwap": [204, 304, "4xx", "5xx"]}'>`,
		`htmx:before:history:update`,
		`src="/static/js/htmx.min.js"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("base layout missing %s", want)
		}
	}

	_, js := do(t, s, httptest.NewRequest(http.MethodGet, "/static/js/htmx.min.js", nil))
	if !strings.Contains(js, `version="4.0.2"`) {
		t.Error("vendored htmx is not 4.0.2")
	}
}

func TestDashboardPollsWithMorph(t *testing.T) {
	s, store := newTestServer(t)
	nodeID := seedNode(t, store)

	_, body := do(t, s, httptest.NewRequest(http.MethodGet, "/d/view/ops", nil))
	id := strconv.Itoa(nodeID)
	for _, want := range []string{
		`id="node-body-` + id + `"`,
		`hx-get="/api/node/data/` + id + `"`,
		`hx-swap="innerMorph"`,
		`hx-target="#node-` + id + `" hx-swap="delete"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard missing %s", want)
		}
	}
}

func TestNodeDataHasStableIDs(t *testing.T) {
	s, store := newTestServer(t)
	nodeID := seedNode(t, store)
	id := strconv.Itoa(nodeID)
	node, err := store.GetNodeByID(nodeID)
	if err != nil {
		t.Fatal(err)
	}
	// Groups are keyed by query id, so reordering queries keeps their elements.
	q := strconv.Itoa(node.Queries[0].ID)

	for range 2 {
		res, body := do(t, s, httptest.NewRequest(http.MethodGet, "/api/node/data/"+id, nil))
		if res.StatusCode != http.StatusOK {
			t.Fatalf("status %d: %s", res.StatusCode, body)
		}
		for _, want := range []string{
			`id="node-` + id + `-content"`,
			`id="node-` + id + `-tiles"`,
			`id="node-` + id + `-q` + q + `-r0"`,
			`id="node-` + id + `-q` + q + `-r1"`,
			">cpu<", ">mem<",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("node data missing %s", want)
			}
		}
	}
}

func TestNodeDelete(t *testing.T) {
	for _, path := range []string{"/n/delete", "/n/delete/"} {
		t.Run(path, func(t *testing.T) {
			s, store := newTestServer(t)
			nodeID := seedNode(t, store)
			id := strconv.Itoa(nodeID)

			get := httptest.NewRequest(http.MethodGet, path+"?id="+id, nil)
			do(t, s, get)
			if _, err := store.GetNodeByID(nodeID); err != nil {
				t.Fatalf("GET deleted the node: %v", err)
			}

			form := url.Values{"id": {id}}
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			res, body := do(t, s, req)
			if res.StatusCode != http.StatusOK {
				t.Fatalf("status %d: %s", res.StatusCode, body)
			}
			if _, err := store.GetNodeByID(nodeID); err == nil {
				t.Error("node still exists after delete")
			}
		})
	}
}

// seedNode creates a dashboard "ops" with one status node fed by a webhook
// datasource holding two rows, and returns the node id.
func seedNode(t *testing.T, store *db.Store) int {
	t.Helper()
	if err := store.CreateDashboard(model.Dashboard{Slug: "ops", Name: "Ops", RefreshInterval: 30}); err != nil {
		t.Fatal(err)
	}
	dash, err := store.GetDashboardBySlug("ops")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateDatasource(model.Datasource{
		Name: "hook", Type: "webhook", DSN: "",
		LastPayload: `[{"name":"cpu","value":5},{"name":"mem","value":7}]`,
	}); err != nil {
		t.Fatal(err)
	}
	ds, err := store.GetDatasourceByName("hook")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateNode(model.Node{
		DashboardID: dash.ID, DatasourceID: ds.ID, Slug: "load", Type: "status", Title: "Load",
		LabelPosition: "above", ColorMode: "text", W: 24, H: 12,
		Queries: []model.NodeQuery{{LabelKey: "name", ValueKey: "value"}},
	}); err != nil {
		t.Fatal(err)
	}
	nodes, err := store.GetNodesByDashboard(dash.ID)
	if err != nil || len(nodes) != 1 {
		t.Fatalf("seeded nodes: %v (err %v)", nodes, err)
	}
	return nodes[0].ID
}

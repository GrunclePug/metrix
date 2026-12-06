package db

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/grunclepug/metrix/internal/model"
)

func TestDashboardGroupingAndCloning(t *testing.T) {
	store := newTestStore(t)

	// 1. Test group creation
	if err := store.CreateDashboardGroup("Prod Systems"); err != nil {
		t.Fatalf("failed to create group: %v", err)
	}
	if err := store.CreateDashboardGroup("Dev Systems"); err != nil {
		t.Fatalf("failed to create group: %v", err)
	}

	grps, err := store.GetAllDashboardGroups()
	if err != nil {
		t.Fatalf("failed to get groups: %v", err)
	}
	if len(grps) != 2 {
		t.Errorf("expected 2 groups, got %d", len(grps))
	}
	if grps[0].Name != "Prod Systems" || grps[1].Name != "Dev Systems" {
		t.Errorf("incorrect group names: %v", grps)
	}

	// 2. Test group rename
	if err := store.UpdateDashboardGroup(grps[0].ID, "Production", grps[0].Weight); err != nil {
		t.Fatalf("failed to rename group: %v", err)
	}
	grps, _ = store.GetAllDashboardGroups()
	if grps[0].Name != "Production" {
		t.Errorf("expected group name Production, got %s", grps[0].Name)
	}

	// 3. Test dashboard creation within a group
	d1 := model.Dashboard{
		Name:            "Core API",
		Slug:            "core-api",
		RefreshInterval: 10,
		GroupID:         grps[0].ID,
	}
	if err := store.CreateDashboard(d1); err != nil {
		t.Fatalf("failed to create dashboard: %v", err)
	}

	d2 := model.Dashboard{
		Name:            "Database Monitor",
		Slug:            "db-monitor",
		RefreshInterval: 30,
	}
	if err := store.CreateDashboard(d2); err != nil {
		t.Fatalf("failed to create dashboard: %v", err)
	}

	dashes, err := store.GetAllDashboards()
	if err != nil {
		t.Fatalf("failed to get dashboards: %v", err)
	}
	if len(dashes) != 2 {
		t.Errorf("expected 2 dashboards, got %d", len(dashes))
	}

	// Verify group association
	if dashes[0].GroupID != grps[0].ID {
		t.Errorf("expected GroupID %d, got %v", grps[0].ID, dashes[0].GroupID)
	}
	if dashes[1].GroupID != 0 {
		t.Errorf("expected GroupID 0, got %v", dashes[1].GroupID)
	}

	// 4. Test Node creation inside dashboard
	n := model.Node{
		DashboardID:  dashes[0].ID,
		Slug:         "cpu-status",
		Type:         "status",
		Title:        "CPU utilization",
		ScaleContent: true,
		Queries: []model.NodeQuery{
			{
				Query:    "SELECT cpu FROM system",
				ValueKey: "cpu",
				LabelKey: "host",
				Rules: []model.Rule{
					{
						Operator: ">",
						Value:    "90",
						State:    "danger",
					},
				},
			},
		},
	}
	if err := store.CreateNode(n); err != nil {
		t.Fatalf("failed to create node: %v", err)
	}

	// 5. Test Export
	expData, err := store.GetDashboardExportData(dashes[0].ID)
	if err != nil {
		t.Fatalf("failed to export: %v", err)
	}

	var parsed struct {
		Name  string       `json:"name"`
		Nodes []model.Node `json:"nodes"`
	}
	if err := json.Unmarshal([]byte(expData), &parsed); err != nil {
		t.Fatalf("failed to parse exported json: %v", err)
	}
	if parsed.Name != "Core API" || len(parsed.Nodes) != 1 {
		t.Errorf("exported data mismatch: %v", parsed)
	}
	if len(parsed.Nodes[0].Queries) != 1 || len(parsed.Nodes[0].Queries[0].Rules) != 1 {
		t.Errorf("exported nested node data mismatch: %v", parsed.Nodes[0])
	}

	// 6. Test Import
	if err := store.ImportDashboardData(expData); err != nil {
		t.Fatalf("failed to import dashboard: %v", err)
	}
	allDashes, _ := store.GetAllDashboards()
	if len(allDashes) != 3 {
		t.Errorf("expected 3 dashboards after import, got %d", len(allDashes))
	}
	// Verify import name
	if allDashes[2].Name != "Core API" || allDashes[2].Slug != "core-api-1" {
		t.Errorf("imported dashboard has unexpected name/slug: name=%s slug=%s", allDashes[2].Name, allDashes[2].Slug)
	}

	// Verify imported dashboard nodes and queries
	impNodes, err := store.GetNodesByDashboard(allDashes[2].ID)
	if err != nil {
		t.Fatalf("failed to get imported nodes: %v", err)
	}
	if len(impNodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(impNodes))
	}
	if len(impNodes[0].Queries) != 1 {
		t.Fatalf("expected 1 query on imported node, got %d", len(impNodes[0].Queries))
	}
	if len(impNodes[0].Queries[0].Rules) != 1 {
		t.Fatalf("expected 1 rule on imported query, got %d", len(impNodes[0].Queries[0].Rules))
	}

	// 7. Test Clone
	if err := store.CloneDashboard(dashes[0].ID, "Core API Clone", "core-api-clone"); err != nil {
		t.Fatalf("failed to clone: %v", err)
	}
	allDashes, _ = store.GetAllDashboards()
	if len(allDashes) != 4 {
		t.Errorf("expected 4 dashboards after clone, got %d", len(allDashes))
	}
	if allDashes[3].Name != "Core API Clone" || allDashes[3].Slug != "core-api-clone" {
		t.Errorf("cloned dashboard has unexpected name/slug: name=%s slug=%s", allDashes[3].Name, allDashes[3].Slug)
	}
}

// newTestStore opens a Store on a real file so WAL and both pools are exercised.
func newTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := New(filepath.Join(t.TempDir(), "metrix.db"))
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	return store
}

func TestPragmasApplied(t *testing.T) {
	store := newTestStore(t)

	var fk, sync int
	var journal string
	if err := store.write.QueryRow("PRAGMA foreign_keys").Scan(&fk); err != nil {
		t.Fatal(err)
	}
	if err := store.write.QueryRow("PRAGMA journal_mode").Scan(&journal); err != nil {
		t.Fatal(err)
	}
	if err := store.write.QueryRow("PRAGMA synchronous").Scan(&sync); err != nil {
		t.Fatal(err)
	}
	// synchronous: 1 is NORMAL.
	if fk != 1 || journal != "wal" || sync != 1 {
		t.Errorf("writer: expected foreign_keys=1 journal_mode=wal synchronous=1, got foreign_keys=%d journal_mode=%s synchronous=%d", fk, journal, sync)
	}

	var busy int
	if err := store.read.QueryRow("PRAGMA busy_timeout").Scan(&busy); err != nil {
		t.Fatal(err)
	}
	if busy != 5000 {
		t.Errorf("reader: expected busy_timeout=5000, got %d", busy)
	}
	if _, err := store.read.Exec("INSERT INTO metrix_dashboard_groups (name) VALUES ('x')"); err == nil {
		t.Error("reader accepted a write; expected a read-only connection")
	}
	if got := store.write.Stats().MaxOpenConnections; got != 1 {
		t.Errorf("writer: expected 1 max open connection, got %d", got)
	}
	if got := store.read.Stats().MaxOpenConnections; got != 4 {
		t.Errorf("reader: expected 4 max open connections, got %d", got)
	}
}

// Paths with URI metacharacters or a leading "//" must open the literal file.
func TestPathEscaping(t *testing.T) {
	dir := t.TempDir()
	tests := []struct{ name, open, file string }{
		{"metacharacters", filepath.Join(dir, "my db?mode=ro#x%20.db"), filepath.Join(dir, "my db?mode=ro#x%20.db")},
		{"leading double slash", "/" + filepath.Join(dir, "double.db"), filepath.Join(dir, "double.db")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store, err := New(tt.open)
			if err != nil {
				t.Fatalf("New(%q): %v", tt.open, err)
			}
			if err := store.CreateDashboardGroup("g"); err != nil {
				t.Fatalf("write through escaped path: %v", err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(tt.file); err != nil {
				t.Errorf("database not created at the literal path: %v", err)
			}
		})
	}
}

// An in-memory database cannot be shared by two pools, so it is rejected.
func TestNewRejectsNonFilePaths(t *testing.T) {
	for _, p := range []string{"", ":memory:"} {
		if s, err := New(p); err == nil {
			s.Close()
			t.Errorf("New(%q) succeeded, want an error", p)
		}
	}
}

// Readers see the last committed snapshot while a write transaction is open.
func TestReadersDoNotBlockOnWriter(t *testing.T) {
	store := newTestStore(t)
	if err := store.CreateDashboardGroup("committed"); err != nil {
		t.Fatal(err)
	}

	tx, err := store.write.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("INSERT INTO metrix_dashboard_groups (name) VALUES ('pending')"); err != nil {
		t.Fatal(err)
	}

	done := make(chan []model.DashboardGroup, 1)
	go func() {
		grps, err := store.GetAllDashboardGroups()
		if err != nil {
			t.Errorf("read during write tx: %v", err)
		}
		done <- grps
	}()
	select {
	case grps := <-done:
		if len(grps) != 1 || grps[0].Name != "committed" {
			t.Errorf("expected only the committed group, got %v", grps)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("read blocked behind an open write transaction")
	}

	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	grps, err := store.GetAllDashboardGroups()
	if err != nil {
		t.Fatal(err)
	}
	if len(grps) != 2 {
		t.Errorf("expected 2 groups after commit, got %d", len(grps))
	}
}

// Close checkpoints the WAL into the main database file. An outside connection
// stays open so SQLite's own last-close checkpoint cannot hide a missing one.
func TestCloseCheckpointsWAL(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "metrix.db")
	store, err := New(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	other, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	var n int
	if err := other.QueryRow("SELECT COUNT(*) FROM metrix_dashboard_groups").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateDashboardGroup("g"); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(dbPath + "-wal"); err != nil || fi.Size() == 0 {
		t.Fatalf("expected a non-empty WAL before close (err %v)", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	fi, err := os.Stat(dbPath + "-wal")
	if err != nil {
		t.Fatalf("WAL should remain while another connection is open: %v", err)
	}
	if fi.Size() != 0 {
		t.Errorf("expected a truncated WAL after close, got %d bytes", fi.Size())
	}

	reopened, err := New(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	grps, err := reopened.GetAllDashboardGroups()
	if err != nil || len(grps) != 1 {
		t.Fatalf("expected 1 group after reopen, got %v (err %v)", grps, err)
	}
}

// Migrating a pre-v4 database with legacy per-node queries must complete without deadlocking.
func TestLegacyQueryMigration(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.db")
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE metrix_dashboards (id INTEGER PRIMARY KEY AUTOINCREMENT, slug TEXT UNIQUE NOT NULL, name TEXT NOT NULL, refresh_interval INTEGER DEFAULT 30)`,
		`CREATE TABLE metrix_nodes (id INTEGER PRIMARY KEY AUTOINCREMENT, dashboard_id INTEGER NOT NULL, slug TEXT UNIQUE NOT NULL, type TEXT NOT NULL, title TEXT NOT NULL, query TEXT, label_key TEXT, value_key TEXT, unit TEXT, color_mode TEXT DEFAULT 'text', scale_content INTEGER DEFAULT 0, hide_value INTEGER DEFAULT 0, refresh_interval INTEGER DEFAULT 0, x INTEGER DEFAULT 0, y INTEGER DEFAULT 0, w INTEGER DEFAULT 4, h INTEGER DEFAULT 2, weight INTEGER DEFAULT 0)`,
		`CREATE TABLE metrix_rules (id INTEGER PRIMARY KEY AUTOINCREMENT, node_id INTEGER, property TEXT, operator TEXT NOT NULL, value TEXT NOT NULL, state TEXT NOT NULL)`,
		`INSERT INTO metrix_dashboards (slug, name) VALUES ('legacy', 'Legacy')`,
		`INSERT INTO metrix_nodes (dashboard_id, slug, type, title, query, value_key) VALUES (1, 'a', 'status', 'A', 'SELECT 1', 'v'), (1, 'b', 'status', 'B', 'SELECT 2', 'v')`,
		`INSERT INTO metrix_rules (node_id, operator, value, state) VALUES (1, '>', '5', 'danger')`,
		`PRAGMA user_version = 3`,
	} {
		if _, err := raw.Exec(stmt); err != nil {
			t.Fatalf("seed %q: %v", stmt, err)
		}
	}
	raw.Close()

	type result struct {
		store *Store
		err   error
	}
	done := make(chan result, 1)
	go func() {
		s, err := New(dbPath)
		done <- result{s, err}
	}()

	var store *Store
	select {
	case res := <-done:
		if res.err != nil {
			t.Fatalf("migration failed: %v", res.err)
		}
		store = res.store
	case <-time.After(5 * time.Second):
		t.Fatal("New() did not return; legacy migration deadlocked")
	}
	defer store.Close()

	nodes, err := store.GetNodesByDashboard(1)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 2 {
		t.Fatalf("expected 2 nodes, got %d", len(nodes))
	}
	for _, n := range nodes {
		if len(n.Queries) != 1 {
			t.Fatalf("node %s: expected 1 migrated query, got %d", n.Slug, len(n.Queries))
		}
		wantRules := 0
		if n.Slug == "a" {
			wantRules = 1
		}
		if got := len(n.Queries[0].Rules); got != wantRules {
			t.Errorf("node %s: expected %d rules, got %d", n.Slug, wantRules, got)
		}
	}
}

func TestImportLegacyKeysLeavesValuesAlone(t *testing.T) {
	store := newTestStore(t)

	// The query text contains a legacy key and must survive normalization.
	const query = `SELECT '{"Name": 1}' AS doc`
	legacy, _ := json.Marshal(map[string]interface{}{
		"Name":            "Legacy Board",
		"RefreshInterval": 15,
		"Nodes": []map[string]interface{}{{
			"Slug": "n", "Type": "status", "Title": "N",
			"Queries": []map[string]interface{}{{"Query": query, "ValueKey": "doc"}},
		}},
	})
	if err := store.ImportDashboardData(string(legacy)); err != nil {
		t.Fatalf("import failed: %v", err)
	}

	dash, err := store.GetDashboardBySlug("legacy-board")
	if err != nil {
		t.Fatalf("imported dashboard not found: %v", err)
	}
	if dash.RefreshInterval != 15 {
		t.Errorf("expected refresh interval 15, got %d", dash.RefreshInterval)
	}
	nodes, err := store.GetNodesByDashboard(dash.ID)
	if err != nil || len(nodes) != 1 || len(nodes[0].Queries) != 1 {
		t.Fatalf("unexpected imported nodes: %v %v", nodes, err)
	}
	if got := nodes[0].Queries[0].Query; got != query {
		t.Errorf("query text was altered on import: got %q, want %q", got, query)
	}
}

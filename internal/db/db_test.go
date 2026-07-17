package db

import (
	"encoding/json"
	"testing"

	"github.com/grunclepug/metrix/internal/model"
)

func TestDashboardGroupingAndCloning(t *testing.T) {
	// Create an in-memory store
	store, err := New(":memory:")
	if err != nil {
		t.Fatalf("failed to create memory store: %v", err)
	}
	defer store.Close()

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
		DashboardID:   dashes[0].ID,
		Slug:          "cpu-status",
		Type:          "status",
		Title:         "CPU utilization",
		ScaleContent:  true,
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

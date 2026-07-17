package model

// Dashboard represents a top-level collection of telemetry nodes.
type Dashboard struct {
	ID              int
	Slug            string
	Name            string
	RefreshInterval int
	GroupID         int
	Weight          int
}

type DashboardGroup struct {
	ID         int
	Name       string
	Weight     int
	Dashboards []Dashboard
}

// Node represents a single tile or table on the dashboard grid.
type Node struct {
	ID                 int
	DashboardID        int
	DatasourceID       int // Link to external datasource
	Slug               string
	Type               string // status, table
	Title              string
	LabelPosition      string // 'above' or 'left'
	ColorMode          string // 'text' or 'background'
	ScaleContent       bool   // If true, content sizes scale with the node dimensions
	HideValue          bool   // If true, only the label is shown (value is hidden)
	HideThresholdCols  bool   // If true, hide columns matched by rules in table views
	Compact            bool   // If true, render status panel with reduced vertical padding/height
	X, Y, W, H         int
	Weight             int
	RefreshInterval    int
	Queries            []NodeQuery
}

// NodeQuery represents a sub-query with its own settings and rules.
type NodeQuery struct {
	ID           int
	NodeID       int
	Query        string
	LabelKey     string
	CustomLabel  string
	ValueKey     string
	Unit         string
	Weight       int
	Rules        []Rule
}

// Datasource represents an external database source.
type Datasource struct {
	ID          int
	Name        string
	Type        string // mysql, influxdb, json_api, webhook
	DSN         string
	LastPayload string
}

// Rule defines the conditional logic for coloring and status mapping.
type Rule struct {
	ID       int
	QueryID  int    // Linked to NodeQuery.ID
	Property string // Optional: target a different key
	Operator string // ==, !=, >, <, >=, <=, contains, empty
	Value    string // Comparison target
	State    string // e.g. success, warning, danger
}

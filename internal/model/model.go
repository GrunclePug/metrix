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
	ID                 int         `json:"id"`
	DashboardID        int         `json:"dashboard_id"`
	DatasourceID       int         `json:"datasource_id"`
	Slug               string      `json:"slug"`
	Type               string      `json:"type"`
	Title              string      `json:"title"`
	LabelPosition      string      `json:"label_position"`
	ColorMode          string      `json:"color_mode"`
	ScaleContent       bool        `json:"scale_content"`
	HideValue          bool        `json:"hide_value"`
	HideThresholdCols  bool        `json:"hide_threshold_cols"`
	Compact            bool        `json:"compact"`
	X                  int         `json:"x"`
	Y                  int         `json:"y"`
	W                  int         `json:"w"`
	H                  int         `json:"h"`
	Weight             int         `json:"weight"`
	RefreshInterval    int         `json:"refresh_interval"`
	Queries            []NodeQuery `json:"queries"`
}

// NodeQuery represents a sub-query with its own settings and rules.
type NodeQuery struct {
	ID           int    `json:"id"`
	NodeID       int    `json:"node_id"`
	Query        string `json:"query"`
	LabelKey     string `json:"label_key"`
	CustomLabel  string `json:"custom_label"`
	ValueKey     string `json:"value_key"`
	Unit         string `json:"unit"`
	Weight       int    `json:"weight"`
	Rules        []Rule `json:"rules"`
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
	ID       int    `json:"id"`
	QueryID  int    `json:"query_id"`
	Property string `json:"property"`
	Operator string `json:"operator"`
	Value    string `json:"value"`
	State    string `json:"state"`
}

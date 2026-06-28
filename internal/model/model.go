package model

// Dashboard represents a top-level collection of telemetry nodes.
type Dashboard struct {
	ID              int
	Slug            string
	Name            string
	RefreshInterval int
}

// Node represents a single tile or table on the dashboard grid.
type Node struct {
	ID                 int
	DashboardID        int
	DatasourceID       int // Link to external datasource
	Slug               string
	Type               string // status, table
	Title              string
	Query              string
	Unit               string // e.g. %, ms, V
	LabelKey           string // The key to use for the label (e.g., 'server')
	ValueKey           string // The key in the Result map to target (e.g., 'status')
	ColorMode          string // 'text' or 'background'
	ScaleContent       bool   // If true, content sizes scale with the node dimensions
	HideValue          bool   // If true, only the label is shown (value is hidden)
	HideThresholdCols  bool   // If true, hide columns matched by rules in table views
	X, Y, W, H         int
	Weight             int
	RefreshInterval    int
	Rules              []Rule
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
	NodeID   int
	Property string // Optional: target a different key than Node.ValueKey
	Operator string // ==, !=, >, <, >=, <=, contains, empty
	Value    string // Comparison target
	State    string // e.g. success, warning, danger
}


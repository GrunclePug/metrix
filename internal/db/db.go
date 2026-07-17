package db

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/grunclepug/metrix/internal/model"
	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

type Store struct {
	Conn *sql.DB
}

func New(dbPath string) (*Store, error) {
	dsn := fmt.Sprintf("%s?_foreign_keys=on&_journal_mode=WAL", dbPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open sqlite: %w", err)
	}

	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("failed to ping sqlite: %w", err)
	}

	db.SetMaxOpenConns(1)

	// Apply schema (will create tables if not exists)
	if _, err := db.Exec(schema); err != nil {
		return nil, fmt.Errorf("failed to apply schema: %w", err)
	}

	// Migration to double the grid size for twice-as-fine grids (version 2 and version 3)
	var userVersion int
	err = db.QueryRow("PRAGMA user_version").Scan(&userVersion)
	if err == nil {
		if userVersion < 2 {
			if _, err := db.Exec("UPDATE metrix_nodes SET x = x * 2, y = y * 2, w = w * 2, h = h * 2"); err != nil {
				return nil, fmt.Errorf("failed to migrate grid coordinates to version 2: %w", err)
			}
		}
		if userVersion < 3 {
			if _, err := db.Exec("UPDATE metrix_nodes SET x = x * 2, y = y * 2, w = w * 2, h = h * 2"); err != nil {
				return nil, fmt.Errorf("failed to migrate grid coordinates to version 3: %w", err)
			}
			if _, err := db.Exec("PRAGMA user_version = 3"); err != nil {
				return nil, fmt.Errorf("failed to update user_version: %w", err)
			}
		}
		if userVersion < 4 {
			// 1. Add query_id to metrix_rules
			_, _ = db.Exec("ALTER TABLE metrix_rules ADD COLUMN query_id INTEGER")
			
			// 2. Migrate existing queries to metrix_node_queries and update rules
			rows, err := db.Query("SELECT id, query, label_key, value_key, unit FROM metrix_nodes")
			if err == nil {
				defer rows.Close()
				for rows.Next() {
					var nodeID int
					var query, labelKey, valueKey, unit sql.NullString
					if err := rows.Scan(&nodeID, &query, &labelKey, &valueKey, &unit); err == nil {
						qVal := ""
						if query.Valid {
							qVal = query.String
						}
						lkVal := ""
						if labelKey.Valid {
							lkVal = labelKey.String
						}
						vkVal := ""
						if valueKey.Valid {
							vkVal = valueKey.String
						}
						uVal := ""
						if unit.Valid {
							uVal = unit.String
						}
						
						res, err := db.Exec("INSERT INTO metrix_node_queries (node_id, query, label_key, value_key, unit, weight) VALUES (?, ?, ?, ?, ?, 0)",
							nodeID, qVal, lkVal, vkVal, uVal)
						if err == nil {
							queryID, _ := res.LastInsertId()
							_, _ = db.Exec("UPDATE metrix_rules SET query_id = ? WHERE node_id = ?", queryID, nodeID)
						}
					}
				}
			}
			
			if _, err := db.Exec("PRAGMA user_version = 4"); err != nil {
				return nil, fmt.Errorf("failed to update user_version: %w", err)
			}
		}
	}

	// Check if columns exist in metrix_nodes (migration)
	var hasCol, hasHideThreshold, hasCompact, hasLabelPosition bool
	rows, err := db.Query("PRAGMA table_info(metrix_nodes)")
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var cid int
			var name, dtype string
			var notnull, pk int
			var dfltVal interface{}
			if err := rows.Scan(&cid, &name, &dtype, &notnull, &dfltVal, &pk); err == nil {
				if name == "datasource_id" {
					hasCol = true
				}
				if name == "hide_threshold_cols" {
					hasHideThreshold = true
				}
				if name == "compact" {
					hasCompact = true
				}
				if name == "label_position" {
					hasLabelPosition = true
				}
			}
		}
	}
	if !hasCol {
		_, _ = db.Exec("ALTER TABLE metrix_nodes ADD COLUMN datasource_id INTEGER REFERENCES metrix_datasources(id) ON DELETE SET NULL")
	}
	if !hasHideThreshold {
		_, _ = db.Exec("ALTER TABLE metrix_nodes ADD COLUMN hide_threshold_cols INTEGER DEFAULT 0")
	}
	if !hasCompact {
		_, _ = db.Exec("ALTER TABLE metrix_nodes ADD COLUMN compact INTEGER DEFAULT 0")
	}
	if !hasLabelPosition {
		_, _ = db.Exec("ALTER TABLE metrix_nodes ADD COLUMN label_position TEXT DEFAULT 'above'")
	}

	// Rebuild metrix_nodes table if legacy query/value_key columns exist to remove constraints
	var hasObsoleteQuery, hasObsoleteValueKey bool
	infoRows, err := db.Query("PRAGMA table_info(metrix_nodes)")
	if err == nil {
		for infoRows.Next() {
			var cid int
			var name, dtype string
			var notnull, pk int
			var dfltVal interface{}
			if err := infoRows.Scan(&cid, &name, &dtype, &notnull, &dfltVal, &pk); err == nil {
				if name == "query" {
					hasObsoleteQuery = true
				}
				if name == "value_key" {
					hasObsoleteValueKey = true
				}
			}
		}
		infoRows.Close()
	}

	if hasObsoleteQuery || hasObsoleteValueKey {
		// Disable foreign keys temporarily during table copy/drop
		if _, err := db.Exec("PRAGMA foreign_keys = OFF"); err != nil {
			return nil, fmt.Errorf("failed to disable foreign keys: %w", err)
		}

		tx, err := db.Begin()
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()

		if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS metrix_nodes_new (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			dashboard_id INTEGER NOT NULL,
			datasource_id INTEGER,
			slug TEXT UNIQUE NOT NULL,
			type TEXT NOT NULL,
			title TEXT NOT NULL,
			label_position TEXT DEFAULT 'above',
			color_mode TEXT DEFAULT 'text',
			scale_content INTEGER DEFAULT 0,
			hide_value INTEGER DEFAULT 0,
			hide_threshold_cols INTEGER DEFAULT 0,
			compact INTEGER DEFAULT 0,
			refresh_interval INTEGER DEFAULT 0,
			x INTEGER DEFAULT 0,
			y INTEGER DEFAULT 0,
			w INTEGER DEFAULT 48,
			h INTEGER DEFAULT 24,
			weight INTEGER DEFAULT 0,
			FOREIGN KEY (dashboard_id) REFERENCES metrix_dashboards(id) ON DELETE CASCADE,
			FOREIGN KEY (datasource_id) REFERENCES metrix_datasources(id) ON DELETE SET NULL
		)`); err != nil {
			return nil, fmt.Errorf("failed to create metrix_nodes_new: %w", err)
		}

		if _, err := tx.Exec(`INSERT INTO metrix_nodes_new (id, dashboard_id, datasource_id, slug, type, title, label_position, color_mode, scale_content, hide_value, hide_threshold_cols, compact, refresh_interval, x, y, w, h, weight)
			SELECT id, dashboard_id, datasource_id, slug, type, title, label_position, color_mode, scale_content, hide_value, hide_threshold_cols, compact, refresh_interval, x, y, w, h, weight FROM metrix_nodes`); err != nil {
			return nil, fmt.Errorf("failed to copy data to metrix_nodes_new: %w", err)
		}

		if _, err := tx.Exec("DROP TABLE metrix_nodes"); err != nil {
			return nil, fmt.Errorf("failed to drop old metrix_nodes: %w", err)
		}

		if _, err := tx.Exec("ALTER TABLE metrix_nodes_new RENAME TO metrix_nodes"); err != nil {
			return nil, fmt.Errorf("failed to rename metrix_nodes_new: %w", err)
		}

		if err := tx.Commit(); err != nil {
			return nil, err
		}

		if _, err := db.Exec("PRAGMA foreign_keys = ON"); err != nil {
			return nil, fmt.Errorf("failed to re-enable foreign keys: %w", err)
		}
	}

	// Check if custom_label exists in metrix_node_queries (migration)
	var hasCustomLabel bool
	qrows, qerr := db.Query("PRAGMA table_info(metrix_node_queries)")
	if qerr == nil {
		defer qrows.Close()
		for qrows.Next() {
			var cid int
			var name, dtype string
			var notnull, pk int
			var dfltVal interface{}
			if err := qrows.Scan(&cid, &name, &dtype, &notnull, &dfltVal, &pk); err == nil {
				if name == "custom_label" {
					hasCustomLabel = true
				}
			}
		}
	}
	if !hasCustomLabel {
		_, _ = db.Exec("ALTER TABLE metrix_node_queries ADD COLUMN custom_label TEXT")
	}

	// 1. Create metrix_dashboard_groups if not exists (migration)
	_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS metrix_dashboard_groups (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		weight INTEGER DEFAULT 0
	)`)

	// 2. Check columns in metrix_dashboards (migration)
	var hasGroupID, hasDashboardWeight bool
	drows, derr := db.Query("PRAGMA table_info(metrix_dashboards)")
	if derr == nil {
		defer drows.Close()
		for drows.Next() {
			var cid int
			var name, dtype string
			var notnull, pk int
			var dfltVal interface{}
			if err := drows.Scan(&cid, &name, &dtype, &notnull, &dfltVal, &pk); err == nil {
				if name == "group_id" {
					hasGroupID = true
				}
				if name == "weight" {
					hasDashboardWeight = true
				}
			}
		}
	}
	if !hasGroupID {
		_, _ = db.Exec("ALTER TABLE metrix_dashboards ADD COLUMN group_id INTEGER REFERENCES metrix_dashboard_groups(id) ON DELETE SET NULL")
	}
	if !hasDashboardWeight {
		_, _ = db.Exec("ALTER TABLE metrix_dashboards ADD COLUMN weight INTEGER DEFAULT 0")
	}

	// PRAGMA user_version migration (12-column grid to 24-column grid coordinates)
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return nil, fmt.Errorf("failed to get database version: %w", err)
	}

	if version < 1 {
		tx, err := db.Begin()
		if err != nil {
			return nil, fmt.Errorf("failed to start database migration transaction: %w", err)
		}
		defer tx.Rollback()

		if _, err := tx.Exec("UPDATE metrix_nodes SET x = (x - 1) * 2 + 1 WHERE x >= 1"); err != nil {
			return nil, fmt.Errorf("failed to migrate node x coordinates: %w", err)
		}
		if _, err := tx.Exec("UPDATE metrix_nodes SET y = (y - 1) * 2 + 1 WHERE y >= 1"); err != nil {
			return nil, fmt.Errorf("failed to migrate node y coordinates: %w", err)
		}
		if _, err := tx.Exec("UPDATE metrix_nodes SET w = w * 2"); err != nil {
			return nil, fmt.Errorf("failed to migrate node width: %w", err)
		}
		if _, err := tx.Exec("UPDATE metrix_nodes SET h = h * 2"); err != nil {
			return nil, fmt.Errorf("failed to migrate node height: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return nil, fmt.Errorf("failed to commit migration transaction: %w", err)
		}

		if _, err := db.Exec("PRAGMA user_version = 1"); err != nil {
			return nil, fmt.Errorf("failed to update user_version: %w", err)
		}
	}

	return &Store{Conn: db}, nil
}

func (s *Store) Close() error {
	return s.Conn.Close()
}

// --- Dashboard Methods ---

func (s *Store) GetAllDashboards() ([]model.Dashboard, error) {
	rows, err := s.Conn.Query("SELECT id, slug, name, refresh_interval, group_id, weight FROM metrix_dashboards ORDER BY weight ASC, id ASC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var dashes []model.Dashboard
	for rows.Next() {
		var d model.Dashboard
		var grpID sql.NullInt64
		if err := rows.Scan(&d.ID, &d.Slug, &d.Name, &d.RefreshInterval, &grpID, &d.Weight); err != nil {
			return nil, err
		}
		if grpID.Valid {
			d.GroupID = int(grpID.Int64)
		}
		dashes = append(dashes, d)
	}
	return dashes, nil
}

func (s *Store) GetDashboardBySlug(slug string) (model.Dashboard, error) {
	var d model.Dashboard
	var grpID sql.NullInt64
	err := s.Conn.QueryRow("SELECT id, slug, name, refresh_interval, group_id, weight FROM metrix_dashboards WHERE slug = ?", slug).
		Scan(&d.ID, &d.Slug, &d.Name, &d.RefreshInterval, &grpID, &d.Weight)
	if err == nil && grpID.Valid {
		d.GroupID = int(grpID.Int64)
	}
	return d, err
}

func (s *Store) CreateDashboard(d model.Dashboard) error {
	var grpID interface{} = nil
	if d.GroupID > 0 {
		grpID = d.GroupID
	}
	_, err := s.Conn.Exec("INSERT INTO metrix_dashboards (slug, name, refresh_interval, group_id, weight) VALUES (?, ?, ?, ?, (SELECT IFNULL(MAX(weight), 0) + 1 FROM metrix_dashboards))",
		d.Slug, d.Name, d.RefreshInterval, grpID)
	return err
}

func (s *Store) DeleteDashboard(id int) error {
	_, err := s.Conn.Exec("DELETE FROM metrix_dashboards WHERE id = ?", id)
	return err
}

func (s *Store) GetDashboardByID(id int) (model.Dashboard, error) {
	var d model.Dashboard
	var grpID sql.NullInt64
	err := s.Conn.QueryRow("SELECT id, slug, name, refresh_interval, group_id, weight FROM metrix_dashboards WHERE id = ?", id).
		Scan(&d.ID, &d.Slug, &d.Name, &d.RefreshInterval, &grpID, &d.Weight)
	if err == nil && grpID.Valid {
		d.GroupID = int(grpID.Int64)
	}
	return d, err
}

func (s *Store) UpdateDashboard(d model.Dashboard) error {
	var grpID interface{} = nil
	if d.GroupID > 0 {
		grpID = d.GroupID
	}
	_, err := s.Conn.Exec("UPDATE metrix_dashboards SET slug = ?, name = ?, refresh_interval = ?, group_id = ?, weight = ? WHERE id = ?",
		d.Slug, d.Name, d.RefreshInterval, grpID, d.Weight, d.ID)
	return err
}

// --- Datasource Methods ---

func (s *Store) GetAllDatasources() ([]model.Datasource, error) {
	rows, err := s.Conn.Query("SELECT id, name, type, dsn, IFNULL(last_payload, '') FROM metrix_datasources")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []model.Datasource
	for rows.Next() {
		var ds model.Datasource
		if err := rows.Scan(&ds.ID, &ds.Name, &ds.Type, &ds.DSN, &ds.LastPayload); err != nil {
			return nil, err
		}
		list = append(list, ds)
	}
	return list, nil
}

func (s *Store) GetDatasourceByID(id int) (model.Datasource, error) {
	var ds model.Datasource
	err := s.Conn.QueryRow("SELECT id, name, type, dsn, IFNULL(last_payload, '') FROM metrix_datasources WHERE id = ?", id).
		Scan(&ds.ID, &ds.Name, &ds.Type, &ds.DSN, &ds.LastPayload)
	return ds, err
}

func (s *Store) GetDatasourceByName(name string) (model.Datasource, error) {
	var ds model.Datasource
	err := s.Conn.QueryRow("SELECT id, name, type, dsn, IFNULL(last_payload, '') FROM metrix_datasources WHERE name = ?", name).
		Scan(&ds.ID, &ds.Name, &ds.Type, &ds.DSN, &ds.LastPayload)
	return ds, err
}

func (s *Store) CreateDatasource(ds model.Datasource) error {
	_, err := s.Conn.Exec("INSERT INTO metrix_datasources (name, type, dsn, last_payload) VALUES (?, ?, ?, ?)",
		ds.Name, ds.Type, ds.DSN, ds.LastPayload)
	return err
}

func (s *Store) UpdateDatasource(ds model.Datasource) error {
	_, err := s.Conn.Exec("UPDATE metrix_datasources SET name = ?, type = ?, dsn = ? WHERE id = ?",
		ds.Name, ds.Type, ds.DSN, ds.ID)
	return err
}

func (s *Store) UpdateWebhookPayload(id int, payload string) error {
	_, err := s.Conn.Exec("UPDATE metrix_datasources SET last_payload = ? WHERE id = ?", payload, id)
	return err
}

func (s *Store) DeleteDatasource(id int) error {
	_, err := s.Conn.Exec("DELETE FROM metrix_datasources WHERE id = ?", id)
	return err
}

func (s *Store) GetNodeByID(id int) (model.Node, error) {
	var n model.Node
	var dsID sql.NullInt64
	err := s.Conn.QueryRow(`SELECT id, dashboard_id, datasource_id, slug, type, title, label_position, color_mode, scale_content, hide_value, hide_threshold_cols, compact, refresh_interval, x, y, w, h, weight 
		FROM metrix_nodes WHERE id = ?`, id).
		Scan(&n.ID, &n.DashboardID, &dsID, &n.Slug, &n.Type, &n.Title, &n.LabelPosition, &n.ColorMode, &n.ScaleContent, &n.HideValue, &n.HideThresholdCols, &n.Compact, &n.RefreshInterval, &n.X, &n.Y, &n.W, &n.H, &n.Weight)

	if err == nil {
		if dsID.Valid {
			n.DatasourceID = int(dsID.Int64)
		}
		n.Queries, _ = s.GetQueriesByNode(n.ID)
	}
	return n, err
}

func (s *Store) GetNodesByDashboard(dashboardID int) ([]model.Node, error) {
	rows, err := s.Conn.Query(`SELECT id, dashboard_id, datasource_id, slug, type, title, label_position, color_mode, scale_content, hide_value, hide_threshold_cols, compact, refresh_interval, x, y, w, h, weight 
		FROM metrix_nodes WHERE dashboard_id = ?`, dashboardID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var nodes []model.Node
	for rows.Next() {
		var n model.Node
		var dsID sql.NullInt64
		err := rows.Scan(&n.ID, &n.DashboardID, &dsID, &n.Slug, &n.Type, &n.Title, &n.LabelPosition, &n.ColorMode, &n.ScaleContent, &n.HideValue, &n.HideThresholdCols, &n.Compact, &n.RefreshInterval, &n.X, &n.Y, &n.W, &n.H, &n.Weight)
		if err != nil {
			return nil, err
		}
		if dsID.Valid {
			n.DatasourceID = int(dsID.Int64)
		}
		nodes = append(nodes, n)
	}
	rows.Close()

	for i := range nodes {
		queries, err := s.GetQueriesByNode(nodes[i].ID)
		if err != nil {
			return nil, err
		}
		nodes[i].Queries = queries
	}

	return nodes, nil
}

func (s *Store) CreateNode(n model.Node) error {
	tx, err := s.Conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var dsVal interface{}
	if n.DatasourceID > 0 {
		dsVal = n.DatasourceID
	} else {
		dsVal = nil
	}

	res, err := tx.Exec(`INSERT INTO metrix_nodes (dashboard_id, datasource_id, slug, type, title, label_position, color_mode, scale_content, hide_value, hide_threshold_cols, compact, refresh_interval, w, h, weight) 
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, (SELECT IFNULL(MAX(weight), 0) + 1 FROM metrix_nodes WHERE dashboard_id = ?))`,
		n.DashboardID, dsVal, n.Slug, n.Type, n.Title, n.LabelPosition, n.ColorMode, n.ScaleContent, n.HideValue, n.HideThresholdCols, n.Compact, n.RefreshInterval, n.W, n.H, n.DashboardID)
	if err != nil {
		return err
	}

	nodeID, _ := res.LastInsertId()

	for _, q := range n.Queries {
		qRes, err := tx.Exec(`INSERT INTO metrix_node_queries (node_id, query, label_key, custom_label, value_key, unit, weight) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			nodeID, q.Query, q.LabelKey, q.CustomLabel, q.ValueKey, q.Unit, q.Weight)
		if err != nil {
			return err
		}
		queryID, _ := qRes.LastInsertId()
		for _, r := range q.Rules {
			if _, err := tx.Exec(`INSERT INTO metrix_rules (node_id, query_id, property, operator, value, state) VALUES (?, ?, ?, ?, ?, ?)`,
				nodeID, queryID, r.Property, r.Operator, r.Value, r.State); err != nil {
				return err
			}
		}
	}

	return tx.Commit()
}

func (s *Store) UpdateNode(n model.Node) error {
	tx, err := s.Conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var dsVal interface{}
	if n.DatasourceID > 0 {
		dsVal = n.DatasourceID
	} else {
		dsVal = nil
	}

	_, err = tx.Exec(`UPDATE metrix_nodes SET title = ?, slug = ?, type = ?, label_position = ?, color_mode = ?, scale_content = ?, hide_value = ?, hide_threshold_cols = ?, compact = ?, refresh_interval = ?, datasource_id = ? WHERE id = ?`,
		n.Title, n.Slug, n.Type, n.LabelPosition, n.ColorMode, n.ScaleContent, n.HideValue, n.HideThresholdCols, n.Compact, n.RefreshInterval, dsVal, n.ID)
	if err != nil {
		return err
	}

	// Deletes all queries (cascades deletes to rules)
	if _, err := tx.Exec("DELETE FROM metrix_node_queries WHERE node_id = ?", n.ID); err != nil {
		return err
	}

	for _, q := range n.Queries {
		qRes, err := tx.Exec(`INSERT INTO metrix_node_queries (node_id, query, label_key, custom_label, value_key, unit, weight) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			n.ID, q.Query, q.LabelKey, q.CustomLabel, q.ValueKey, q.Unit, q.Weight)
		if err != nil {
			return err
		}
		queryID, _ := qRes.LastInsertId()
		for _, r := range q.Rules {
			if _, err := tx.Exec(`INSERT INTO metrix_rules (node_id, query_id, property, operator, value, state) VALUES (?, ?, ?, ?, ?, ?)`,
				n.ID, queryID, r.Property, r.Operator, r.Value, r.State); err != nil {
				return err
			}
		}
	}

	return tx.Commit()
}

func (s *Store) UpdateNodePosition(id, x, y, w, h, weight int) error {
	_, err := s.Conn.Exec("UPDATE metrix_nodes SET x = ?, y = ?, w = ?, h = ?, weight = ? WHERE id = ?", x, y, w, h, weight, id)
	return err
}

func (s *Store) DeleteNode(id int) error {
	_, err := s.Conn.Exec("DELETE FROM metrix_nodes WHERE id = ?", id)
	return err
}

// --- Query Methods ---

func (s *Store) GetQueriesByNode(nodeID int) ([]model.NodeQuery, error) {
	rows, err := s.Conn.Query(`SELECT id, node_id, query, label_key, custom_label, value_key, unit, weight 
		FROM metrix_node_queries WHERE node_id = ? ORDER BY weight ASC, id ASC`, nodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var queries []model.NodeQuery
	for rows.Next() {
		var q model.NodeQuery
		var customLabel sql.NullString
		if err := rows.Scan(&q.ID, &q.NodeID, &q.Query, &q.LabelKey, &customLabel, &q.ValueKey, &q.Unit, &q.Weight); err != nil {
			return nil, err
		}
		if customLabel.Valid {
			q.CustomLabel = customLabel.String
		}
		queries = append(queries, q)
	}
	rows.Close()

	for i := range queries {
		var rerr error
		queries[i].Rules, rerr = s.GetRulesByQuery(queries[i].ID)
		if rerr != nil {
			return nil, rerr
		}
	}

	return queries, nil
}

// --- Rule Methods ---

func (s *Store) GetRulesByQuery(queryID int) ([]model.Rule, error) {
	rows, err := s.Conn.Query("SELECT id, query_id, property, operator, value, state FROM metrix_rules WHERE query_id = ?", queryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var rules []model.Rule
	for rows.Next() {
		var r model.Rule
		var prop sql.NullString
		if err := rows.Scan(&r.ID, &r.QueryID, &prop, &r.Operator, &r.Value, &r.State); err != nil {
			return nil, err
		}
		if prop.Valid {
			r.Property = prop.String
		}
		rules = append(rules, r)
	}
	return rules, nil
}

// --- Dashboard Group Methods ---

func (s *Store) GetAllDashboardGroups() ([]model.DashboardGroup, error) {
	rows, err := s.Conn.Query("SELECT id, name, weight FROM metrix_dashboard_groups ORDER BY weight ASC, id ASC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var groups []model.DashboardGroup
	for rows.Next() {
		var g model.DashboardGroup
		if err := rows.Scan(&g.ID, &g.Name, &g.Weight); err != nil {
			return nil, err
		}
		groups = append(groups, g)
	}
	return groups, nil
}

func (s *Store) CreateDashboardGroup(name string) error {
	_, err := s.Conn.Exec("INSERT INTO metrix_dashboard_groups (name, weight) VALUES (?, (SELECT IFNULL(MAX(weight), 0) + 1 FROM metrix_dashboard_groups))", name)
	return err
}

func (s *Store) DeleteDashboardGroup(id int) error {
	_, err := s.Conn.Exec("DELETE FROM metrix_dashboard_groups WHERE id = ?", id)
	return err
}

func (s *Store) UpdateDashboardGroup(id int, name string, weight int) error {
	_, err := s.Conn.Exec("UPDATE metrix_dashboard_groups SET name = ?, weight = ? WHERE id = ?", name, weight, id)
	return err
}

func (s *Store) UpdateDashboardGroupAssociation(dashID int, groupID *int, weight int) error {
	var grpVal interface{}
	if groupID != nil && *groupID > 0 {
		grpVal = *groupID
	} else {
		grpVal = nil
	}
	_, err := s.Conn.Exec("UPDATE metrix_dashboards SET group_id = ?, weight = ? WHERE id = ?", grpVal, weight, dashID)
	return err
}

func (s *Store) CloneDashboard(id int, newName string, newSlug string) error {
	tx, err := s.Conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// 1. Get original dashboard details
	var oldDash model.Dashboard
	var grpID sql.NullInt64
	if err := tx.QueryRow("SELECT slug, name, refresh_interval, group_id, weight FROM metrix_dashboards WHERE id = ?", id).
		Scan(&oldDash.Slug, &oldDash.Name, &oldDash.RefreshInterval, &grpID, &oldDash.Weight); err != nil {
		return err
	}

	var gVal interface{} = nil
	if grpID.Valid {
		gVal = grpID.Int64
	}

	// 2. Insert new dashboard
	res, err := tx.Exec("INSERT INTO metrix_dashboards (slug, name, refresh_interval, group_id, weight) VALUES (?, ?, ?, ?, (SELECT IFNULL(MAX(weight), 0) + 1 FROM metrix_dashboards))",
		newSlug, newName, oldDash.RefreshInterval, gVal)
	if err != nil {
		return err
	}
	newDashID, _ := res.LastInsertId()

	// 3. Clone all nodes
	rows, err := tx.Query(`SELECT id, datasource_id, slug, type, title, label_position, color_mode, scale_content, hide_value, hide_threshold_cols, compact, refresh_interval, x, y, w, h, weight 
		FROM metrix_nodes WHERE dashboard_id = ?`, id)
	if err != nil {
		return err
	}
	defer rows.Close()

	type nodeInfo struct {
		oldID  int
		newNodeID int64
	}
	var nodes []nodeInfo

	for rows.Next() {
		var oldID int
		var dsID sql.NullInt64
		var slug, typ, title, labelPos, colorMode string
		var scale, hideVal, hideThres, compact, refresh, x, y, w, h, weight int
		if err := rows.Scan(&oldID, &dsID, &slug, &typ, &title, &labelPos, &colorMode, &scale, &hideVal, &hideThres, &compact, &refresh, &x, &y, &w, &h, &weight); err != nil {
			return err
		}

		var dsVal interface{} = nil
		if dsID.Valid {
			dsVal = dsID.Int64
		}

		// Generate cloned node slug (must be unique)
		clonedNodeSlug := fmt.Sprintf("%s-clone-%d", slug, newDashID)

		nodeRes, err := tx.Exec(`INSERT INTO metrix_nodes (dashboard_id, datasource_id, slug, type, title, label_position, color_mode, scale_content, hide_value, hide_threshold_cols, compact, refresh_interval, x, y, w, h, weight) 
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			newDashID, dsVal, clonedNodeSlug, typ, title, labelPos, colorMode, scale, hideVal, hideThres, compact, refresh, x, y, w, h, weight)
		if err != nil {
			return err
		}
		newNodeID, _ := nodeRes.LastInsertId()
		nodes = append(nodes, nodeInfo{oldID: oldID, newNodeID: newNodeID})
	}
	rows.Close() // Close early before inserting sub-queries

	// For each cloned node, clone its queries and rules
	for _, n := range nodes {
		qrows, err := tx.Query("SELECT id, query, label_key, custom_label, value_key, unit, weight FROM metrix_node_queries WHERE node_id = ?", n.oldID)
		if err != nil {
			return err
		}
		
		type queryInfo struct {
			oldID int
			newID int64
		}
		var queries []queryInfo

		for qrows.Next() {
			var oldQID int
			var query, lKey, cLabel, vKey, unit string
			var weight int
			if err := qrows.Scan(&oldQID, &query, &lKey, &cLabel, &vKey, &unit, &weight); err != nil {
				qrows.Close()
				return err
			}
			qRes, err := tx.Exec("INSERT INTO metrix_node_queries (node_id, query, label_key, custom_label, value_key, unit, weight) VALUES (?, ?, ?, ?, ?, ?, ?)",
				n.newNodeID, query, lKey, cLabel, vKey, unit, weight)
			if err != nil {
				qrows.Close()
				return err
			}
			newQID, _ := qRes.LastInsertId()
			queries = append(queries, queryInfo{oldID: oldQID, newID: newQID})
		}
		qrows.Close()

		// Clone rules for each query
		for _, q := range queries {
			rrows, err := tx.Query("SELECT property, operator, value, state FROM metrix_rules WHERE query_id = ?", q.oldID)
			if err != nil {
				return err
			}
			for rrows.Next() {
				var prop, op, val, state string
				if err := rrows.Scan(&prop, &op, &val, &state); err != nil {
					rrows.Close()
					return err
				}
				if _, err := tx.Exec("INSERT INTO metrix_rules (node_id, query_id, property, operator, value, state) VALUES (?, ?, ?, ?, ?, ?)",
					n.newNodeID, q.newID, prop, op, val, state); err != nil {
					rrows.Close()
					return err
				}
			}
			rrows.Close()
		}
	}

	return tx.Commit()
}

func (s *Store) GetDashboardExportData(dashboardID int) (string, error) {
	dash, err := s.GetDashboardByID(dashboardID)
	if err != nil {
		return "", err
	}

	// Fetch all nodes
	nodes, err := s.GetNodesByDashboard(dashboardID)
	if err != nil {
		return "", err
	}

	// For each node, load queries and rules
	for i, n := range nodes {
		queries, err := s.GetQueriesByNode(n.ID)
		if err != nil {
			return "", err
		}
		nodes[i].Queries = queries
	}

	export := map[string]interface{}{
		"name":             dash.Name,
		"refresh_interval": dash.RefreshInterval,
		"nodes":            nodes,
	}

	b, err := json.Marshal(export)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (s *Store) ImportDashboardData(jsonData string) error {
	// Normalize legacy capitalized JSON keys for backward compatibility
	replacements := map[string]string{
		"Name":              "name",
		"RefreshInterval":   "refresh_interval",
		"Nodes":             "nodes",
		"ID":                "id",
		"DashboardID":       "dashboard_id",
		"DatasourceID":      "datasource_id",
		"Slug":              "slug",
		"Type":              "type",
		"Title":             "title",
		"LabelPosition":     "label_position",
		"ColorMode":         "color_mode",
		"ScaleContent":      "scale_content",
		"HideValue":         "hide_value",
		"HideThresholdCols": "hide_threshold_cols",
		"Compact":           "compact",
		"X":                 "x",
		"Y":                 "y",
		"W":                 "w",
		"H":                 "h",
		"Weight":            "weight",
		"Queries":           "queries",
		"Query":             "query",
		"LabelKey":          "label_key",
		"CustomLabel":       "custom_label",
		"ValueKey":          "value_key",
		"Unit":              "unit",
		"Rules":             "rules",
		"QueryID":           "query_id",
		"Property":          "property",
		"Operator":          "operator",
		"State":             "state",
	}
	for oldKey, newKey := range replacements {
		jsonData = strings.ReplaceAll(jsonData, `"`+oldKey+`":`, `"`+newKey+`":`)
	}

	type legacyNode struct {
		model.Node
		LegacyQuery    string       `json:"query"`
		LegacyLabelKey string       `json:"label_key"`
		LegacyValKey   string       `json:"value_key"`
		LegacyUnit     string       `json:"unit"`
		LegacyRules    []model.Rule `json:"rules"`
	}

	var exp struct {
		Name            string       `json:"name"`
		RefreshInterval int          `json:"refresh_interval"`
		Nodes           []legacyNode `json:"nodes"`
	}
	if err := json.Unmarshal([]byte(jsonData), &exp); err != nil {
		return fmt.Errorf("invalid json: %w", err)
	}

	tx, err := s.Conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Generate a unique slug for the imported dashboard
	baseSlug := slugify(exp.Name)
	if baseSlug == "" {
		baseSlug = "imported"
	}
	slug := baseSlug
	count := 1
	for {
		var exists int
		_ = tx.QueryRow("SELECT COUNT(*) FROM metrix_dashboards WHERE slug = ?", slug).Scan(&exists)
		if exists == 0 {
			break
		}
		slug = fmt.Sprintf("%s-%d", baseSlug, count)
		count++
	}

	// Create dashboard
	res, err := tx.Exec("INSERT INTO metrix_dashboards (slug, name, refresh_interval, weight) VALUES (?, ?, ?, (SELECT IFNULL(MAX(weight), 0) + 1 FROM metrix_dashboards))",
		slug, exp.Name, exp.RefreshInterval)
	if err != nil {
		return err
	}
	dashID, _ := res.LastInsertId()

	// Insert nodes
	for _, ln := range exp.Nodes {
		n := ln.Node
		if len(n.Queries) == 0 && (ln.LegacyQuery != "" || ln.LegacyValKey != "") {
			n.Queries = []model.NodeQuery{
				{
					Query:    ln.LegacyQuery,
					LabelKey: ln.LegacyLabelKey,
					ValueKey: ln.LegacyValKey,
					Unit:     ln.LegacyUnit,
					Rules:    ln.LegacyRules,
				},
			}
		}

		var dsVal interface{} = nil
		if n.DatasourceID > 0 {
			dsVal = n.DatasourceID
		}

		clonedNodeSlug := fmt.Sprintf("%s-imp-%d", n.Slug, dashID)
		// Ensure clonedNodeSlug is unique
		ncount := 1
		for {
			var nexists int
			_ = tx.QueryRow("SELECT COUNT(*) FROM metrix_nodes WHERE slug = ?", clonedNodeSlug).Scan(&nexists)
			if nexists == 0 {
				break
			}
			clonedNodeSlug = fmt.Sprintf("%s-imp-%d-%d", n.Slug, dashID, ncount)
			ncount++
		}

		nodeRes, err := tx.Exec(`INSERT INTO metrix_nodes (dashboard_id, datasource_id, slug, type, title, label_position, color_mode, scale_content, hide_value, hide_threshold_cols, compact, refresh_interval, x, y, w, h, weight) 
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			dashID, dsVal, clonedNodeSlug, n.Type, n.Title, n.LabelPosition, n.ColorMode, n.ScaleContent, n.HideValue, n.HideThresholdCols, n.Compact, n.RefreshInterval, n.X, n.Y, n.W, n.H, n.Weight)
		if err != nil {
			return err
		}
		newNodeID, _ := nodeRes.LastInsertId()

		// Insert queries
		for _, q := range n.Queries {
			qRes, err := tx.Exec("INSERT INTO metrix_node_queries (node_id, query, label_key, custom_label, value_key, unit, weight) VALUES (?, ?, ?, ?, ?, ?, ?)",
				newNodeID, q.Query, q.LabelKey, q.CustomLabel, q.ValueKey, q.Unit, q.Weight)
			if err != nil {
				return err
			}
			newQID, _ := qRes.LastInsertId()

			// Insert rules
			for _, r := range q.Rules {
				if _, err := tx.Exec("INSERT INTO metrix_rules (node_id, query_id, property, operator, value, state) VALUES (?, ?, ?, ?, ?, ?)",
					newNodeID, newQID, r.Property, r.Operator, r.Value, r.State); err != nil {
					return err
				}
			}
		}
	}

	return tx.Commit()
}

func slugify(s string) string {
	s = strings.ToLower(s)
	var res []rune
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			res = append(res, r)
		} else if r == ' ' || r == '-' || r == '_' {
			res = append(res, '-')
		}
	}
	return strings.Trim(string(res), "-")
}

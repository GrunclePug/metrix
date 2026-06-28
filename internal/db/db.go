package db

import (
	"database/sql"
	_ "embed"
	"fmt"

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

	// Apply schema (will create tables if not exists)
	if _, err := db.Exec(schema); err != nil {
		return nil, fmt.Errorf("failed to apply schema: %w", err)
	}

	// Check if columns exist in metrix_nodes (migration)
	var hasCol, hasHideThreshold bool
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
			}
		}
	}
	if !hasCol {
		_, _ = db.Exec("ALTER TABLE metrix_nodes ADD COLUMN datasource_id INTEGER REFERENCES metrix_datasources(id) ON DELETE SET NULL")
	}
	if !hasHideThreshold {
		_, _ = db.Exec("ALTER TABLE metrix_nodes ADD COLUMN hide_threshold_cols INTEGER DEFAULT 0")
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
	rows, err := s.Conn.Query("SELECT id, slug, name, refresh_interval FROM metrix_dashboards")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var dashes []model.Dashboard
	for rows.Next() {
		var d model.Dashboard
		if err := rows.Scan(&d.ID, &d.Slug, &d.Name, &d.RefreshInterval); err != nil {
			return nil, err
		}
		dashes = append(dashes, d)
	}
	return dashes, nil
}

func (s *Store) GetDashboardBySlug(slug string) (model.Dashboard, error) {
	var d model.Dashboard
	err := s.Conn.QueryRow("SELECT id, slug, name, refresh_interval FROM metrix_dashboards WHERE slug = ?", slug).
		Scan(&d.ID, &d.Slug, &d.Name, &d.RefreshInterval)
	return d, err
}

func (s *Store) CreateDashboard(d model.Dashboard) error {
	_, err := s.Conn.Exec("INSERT INTO metrix_dashboards (slug, name, refresh_interval) VALUES (?, ?, ?)",
		d.Slug, d.Name, d.RefreshInterval)
	return err
}

func (s *Store) DeleteDashboard(id int) error {
	_, err := s.Conn.Exec("DELETE FROM metrix_dashboards WHERE id = ?", id)
	return err
}

func (s *Store) GetDashboardByID(id int) (model.Dashboard, error) {
	var d model.Dashboard
	err := s.Conn.QueryRow("SELECT id, slug, name, refresh_interval FROM metrix_dashboards WHERE id = ?", id).
		Scan(&d.ID, &d.Slug, &d.Name, &d.RefreshInterval)
	return d, err
}

func (s *Store) UpdateDashboard(d model.Dashboard) error {
	_, err := s.Conn.Exec("UPDATE metrix_dashboards SET slug = ?, name = ?, refresh_interval = ? WHERE id = ?",
		d.Slug, d.Name, d.RefreshInterval, d.ID)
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

// --- Node Methods ---

func (s *Store) GetNodeByID(id int) (model.Node, error) {
	var n model.Node
	var dsID sql.NullInt64
	err := s.Conn.QueryRow(`SELECT id, dashboard_id, datasource_id, slug, type, title, query, unit, label_key, value_key, color_mode, scale_content, hide_value, hide_threshold_cols, refresh_interval, x, y, w, h, weight 
		FROM metrix_nodes WHERE id = ?`, id).
		Scan(&n.ID, &n.DashboardID, &dsID, &n.Slug, &n.Type, &n.Title, &n.Query, &n.Unit, &n.LabelKey, &n.ValueKey, &n.ColorMode, &n.ScaleContent, &n.HideValue, &n.HideThresholdCols, &n.RefreshInterval, &n.X, &n.Y, &n.W, &n.H, &n.Weight)

	if err == nil {
		if dsID.Valid {
			n.DatasourceID = int(dsID.Int64)
		}
		n.Rules, _ = s.GetRulesByNode(n.ID)
	}
	return n, err
}

func (s *Store) GetNodesByDashboard(dashboardID int) ([]model.Node, error) {
	rows, err := s.Conn.Query(`SELECT id, dashboard_id, datasource_id, slug, type, title, query, unit, label_key, value_key, color_mode, scale_content, hide_value, hide_threshold_cols, refresh_interval, x, y, w, h, weight 
		FROM metrix_nodes WHERE dashboard_id = ?`, dashboardID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var nodes []model.Node
	for rows.Next() {
		var n model.Node
		var dsID sql.NullInt64
		err := rows.Scan(&n.ID, &n.DashboardID, &dsID, &n.Slug, &n.Type, &n.Title, &n.Query, &n.Unit, &n.LabelKey, &n.ValueKey, &n.ColorMode, &n.ScaleContent, &n.HideValue, &n.HideThresholdCols, &n.RefreshInterval, &n.X, &n.Y, &n.W, &n.H, &n.Weight)
		if err != nil {
			return nil, err
		}
		if dsID.Valid {
			n.DatasourceID = int(dsID.Int64)
		}
		n.Rules, _ = s.GetRulesByNode(n.ID)
		nodes = append(nodes, n)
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

	res, err := tx.Exec(`INSERT INTO metrix_nodes (dashboard_id, datasource_id, slug, type, title, query, unit, label_key, value_key, color_mode, scale_content, hide_value, hide_threshold_cols, refresh_interval, w, h, weight) 
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, (SELECT IFNULL(MAX(weight), 0) + 1 FROM metrix_nodes WHERE dashboard_id = ?))`,
		n.DashboardID, dsVal, n.Slug, n.Type, n.Title, n.Query, n.Unit, n.LabelKey, n.ValueKey, n.ColorMode, n.ScaleContent, n.HideValue, n.HideThresholdCols, n.RefreshInterval, n.W, n.H, n.DashboardID)
	if err != nil {
		return err
	}

	nodeID, _ := res.LastInsertId()

	for _, r := range n.Rules {
		if _, err := tx.Exec(`INSERT INTO metrix_rules (node_id, property, operator, value, state) VALUES (?, ?, ?, ?, ?)`,
			nodeID, r.Property, r.Operator, r.Value, r.State); err != nil {
			return err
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

	_, err = tx.Exec(`UPDATE metrix_nodes SET title = ?, slug = ?, type = ?, query = ?, unit = ?, label_key = ?, value_key = ?, color_mode = ?, scale_content = ?, hide_value = ?, hide_threshold_cols = ?, refresh_interval = ?, datasource_id = ? WHERE id = ?`,
		n.Title, n.Slug, n.Type, n.Query, n.Unit, n.LabelKey, n.ValueKey, n.ColorMode, n.ScaleContent, n.HideValue, n.HideThresholdCols, n.RefreshInterval, dsVal, n.ID)
	if err != nil {
		return err
	}

	if _, err := tx.Exec("DELETE FROM metrix_rules WHERE node_id = ?", n.ID); err != nil {
		return err
	}

	for _, r := range n.Rules {
		if _, err := tx.Exec(`INSERT INTO metrix_rules (node_id, property, operator, value, state) VALUES (?, ?, ?, ?, ?)`,
			n.ID, r.Property, r.Operator, r.Value, r.State); err != nil {
			return err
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

// --- Rule Methods ---

func (s *Store) GetRulesByNode(nodeID int) ([]model.Rule, error) {
	rows, err := s.Conn.Query("SELECT id, node_id, property, operator, value, state FROM metrix_rules WHERE node_id = ?", nodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var rules []model.Rule
	for rows.Next() {
		var r model.Rule
		if err := rows.Scan(&r.ID, &r.NodeID, &r.Property, &r.Operator, &r.Value, &r.State); err != nil {
			return nil, err
		}
		rules = append(rules, r)
	}
	return rules, nil
}

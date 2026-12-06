package db

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/grunclepug/metrix/internal/model"
	"github.com/grunclepug/metrix/internal/util"
	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

// Store holds two pools on the same SQLite file: write has a single
// connection for mutations, write transactions and checkpoints; read serves
// standalone queries concurrently from WAL snapshots.
type Store struct {
	write *sql.DB
	read  *sql.DB
}

// New opens the database at dbPath, migrates it, and returns a Store.
// The write pool is opened, pinged and migrated before the read pool.
func New(dbPath string) (*Store, error) {
	// Two pools on one database need a real file; ":memory:" would give each
	// connection its own empty database.
	if dbPath == "" || dbPath == ":memory:" {
		return nil, fmt.Errorf("sqlite path %q: a database file path is required", dbPath)
	}
	// Clean collapses a leading "//", which SQLite would read as a URI authority.
	uri := "file:" + (&url.URL{Path: filepath.Clean(dbPath)}).EscapedPath()

	write, err := sql.Open("sqlite", uri+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_txlock=immediate")
	if err != nil {
		return nil, fmt.Errorf("open sqlite writer: %w", err)
	}
	write.SetMaxOpenConns(1)
	write.SetMaxIdleConns(1)
	if err := write.Ping(); err != nil {
		write.Close()
		return nil, fmt.Errorf("ping sqlite writer: %w", err)
	}
	if err := migrate(write); err != nil {
		write.Close()
		return nil, err
	}

	read, err := sql.Open("sqlite", uri+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		write.Close()
		return nil, fmt.Errorf("open sqlite reader: %w", err)
	}
	read.SetMaxOpenConns(4)
	read.SetMaxIdleConns(4)
	if err := read.Ping(); err != nil {
		read.Close()
		write.Close()
		return nil, fmt.Errorf("ping sqlite reader: %w", err)
	}

	return &Store{write: write, read: read}, nil
}

func migrate(db *sql.DB) error {
	// Apply schema (will create tables if not exists)
	if _, err := db.Exec(schema); err != nil {
		return fmt.Errorf("failed to apply schema: %w", err)
	}

	// Migration to double the grid size for twice-as-fine grids (version 2 and version 3)
	var userVersion int
	if err := db.QueryRow("PRAGMA user_version").Scan(&userVersion); err != nil {
		return fmt.Errorf("failed to get database version: %w", err)
	}
	if userVersion < 2 {
		if _, err := db.Exec("UPDATE metrix_nodes SET x = x * 2, y = y * 2, w = w * 2, h = h * 2"); err != nil {
			return fmt.Errorf("failed to migrate grid coordinates to version 2: %w", err)
		}
	}
	if userVersion < 3 {
		if _, err := db.Exec("UPDATE metrix_nodes SET x = x * 2, y = y * 2, w = w * 2, h = h * 2"); err != nil {
			return fmt.Errorf("failed to migrate grid coordinates to version 3: %w", err)
		}
		if _, err := db.Exec("PRAGMA user_version = 3"); err != nil {
			return fmt.Errorf("failed to update user_version: %w", err)
		}
	}
	if userVersion < 4 {
		if err := migrateNodeQueries(db); err != nil {
			return fmt.Errorf("failed to migrate node queries to version 4: %w", err)
		}
		if _, err := db.Exec("PRAGMA user_version = 4"); err != nil {
			return fmt.Errorf("failed to update user_version: %w", err)
		}
	}

	// Check if columns exist in metrix_nodes (migration)
	nodeCols, err := columnNames(db, "metrix_nodes")
	if err != nil {
		return err
	}
	nodeColumnMigrations := []struct{ name, ddl string }{
		{"datasource_id", "ALTER TABLE metrix_nodes ADD COLUMN datasource_id INTEGER REFERENCES metrix_datasources(id) ON DELETE SET NULL"},
		{"hide_threshold_cols", "ALTER TABLE metrix_nodes ADD COLUMN hide_threshold_cols INTEGER DEFAULT 0"},
		{"compact", "ALTER TABLE metrix_nodes ADD COLUMN compact INTEGER DEFAULT 0"},
		{"label_position", "ALTER TABLE metrix_nodes ADD COLUMN label_position TEXT DEFAULT 'above'"},
	}
	for _, m := range nodeColumnMigrations {
		if !nodeCols[m.name] {
			if _, err := db.Exec(m.ddl); err != nil {
				return fmt.Errorf("failed to add metrix_nodes.%s: %w", m.name, err)
			}
		}
	}

	// Rebuild metrix_nodes table if legacy query/value_key columns exist to remove constraints
	if nodeCols["query"] || nodeCols["value_key"] {
		if err := rebuildNodesTable(db); err != nil {
			return err
		}
	}

	// Check if custom_label exists in metrix_node_queries (migration)
	queryCols, err := columnNames(db, "metrix_node_queries")
	if err != nil {
		return err
	}
	if !queryCols["custom_label"] {
		if _, err := db.Exec("ALTER TABLE metrix_node_queries ADD COLUMN custom_label TEXT"); err != nil {
			return fmt.Errorf("failed to add metrix_node_queries.custom_label: %w", err)
		}
	}

	// 1. Create metrix_dashboard_groups if not exists (migration)
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS metrix_dashboard_groups (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		weight INTEGER DEFAULT 0
	)`); err != nil {
		return fmt.Errorf("failed to create metrix_dashboard_groups: %w", err)
	}

	// 2. Check columns in metrix_dashboards (migration)
	dashCols, err := columnNames(db, "metrix_dashboards")
	if err != nil {
		return err
	}
	if !dashCols["group_id"] {
		if _, err := db.Exec("ALTER TABLE metrix_dashboards ADD COLUMN group_id INTEGER REFERENCES metrix_dashboard_groups(id) ON DELETE SET NULL"); err != nil {
			return fmt.Errorf("failed to add metrix_dashboards.group_id: %w", err)
		}
	}
	if !dashCols["weight"] {
		if _, err := db.Exec("ALTER TABLE metrix_dashboards ADD COLUMN weight INTEGER DEFAULT 0"); err != nil {
			return fmt.Errorf("failed to add metrix_dashboards.weight: %w", err)
		}
	}

	// PRAGMA user_version migration (12-column grid to 24-column grid coordinates)
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("failed to get database version: %w", err)
	}

	if version < 1 {
		tx, err := db.Begin()
		if err != nil {
			return fmt.Errorf("failed to start database migration transaction: %w", err)
		}
		defer tx.Rollback()

		if _, err := tx.Exec("UPDATE metrix_nodes SET x = (x - 1) * 2 + 1 WHERE x >= 1"); err != nil {
			return fmt.Errorf("failed to migrate node x coordinates: %w", err)
		}
		if _, err := tx.Exec("UPDATE metrix_nodes SET y = (y - 1) * 2 + 1 WHERE y >= 1"); err != nil {
			return fmt.Errorf("failed to migrate node y coordinates: %w", err)
		}
		if _, err := tx.Exec("UPDATE metrix_nodes SET w = w * 2"); err != nil {
			return fmt.Errorf("failed to migrate node width: %w", err)
		}
		if _, err := tx.Exec("UPDATE metrix_nodes SET h = h * 2"); err != nil {
			return fmt.Errorf("failed to migrate node height: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("failed to commit migration transaction: %w", err)
		}

		if _, err := db.Exec("PRAGMA user_version = 1"); err != nil {
			return fmt.Errorf("failed to update user_version: %w", err)
		}
	}

	return nil
}

// columnNames returns the set of column names in table.
func columnNames(db *sql.DB, table string) (map[string]bool, error) {
	rows, err := db.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return nil, fmt.Errorf("failed to inspect %s: %w", table, err)
	}
	defer rows.Close()

	cols := make(map[string]bool)
	for rows.Next() {
		var cid int
		var name, dtype string
		var notnull, pk int
		var dfltVal interface{}
		if err := rows.Scan(&cid, &name, &dtype, &notnull, &dfltVal, &pk); err != nil {
			return nil, fmt.Errorf("failed to inspect %s: %w", table, err)
		}
		cols[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to inspect %s: %w", table, err)
	}
	return cols, nil
}

// migrateNodeQueries moves legacy per-node queries into metrix_node_queries and links their rules.
func migrateNodeQueries(db *sql.DB) error {
	// 1. Add query_id to metrix_rules
	ruleCols, err := columnNames(db, "metrix_rules")
	if err != nil {
		return err
	}
	if !ruleCols["query_id"] {
		if _, err := db.Exec("ALTER TABLE metrix_rules ADD COLUMN query_id INTEGER"); err != nil {
			return fmt.Errorf("failed to add metrix_rules.query_id: %w", err)
		}
	}

	nodeCols, err := columnNames(db, "metrix_nodes")
	if err != nil {
		return err
	}
	if !nodeCols["query"] {
		return nil
	}

	// 2. Migrate existing queries to metrix_node_queries and update rules
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	type legacyQuery struct {
		nodeID                          int
		query, labelKey, valueKey, unit sql.NullString
	}
	var legacy []legacyQuery

	// Buffer rows before writing; the write pool has a single connection.
	rows, err := tx.Query("SELECT id, query, label_key, value_key, unit FROM metrix_nodes")
	if err != nil {
		return err
	}
	for rows.Next() {
		var lq legacyQuery
		if err := rows.Scan(&lq.nodeID, &lq.query, &lq.labelKey, &lq.valueKey, &lq.unit); err != nil {
			rows.Close()
			return err
		}
		legacy = append(legacy, lq)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	for _, lq := range legacy {
		res, err := tx.Exec("INSERT INTO metrix_node_queries (node_id, query, label_key, value_key, unit, weight) VALUES (?, ?, ?, ?, ?, 0)",
			lq.nodeID, lq.query.String, lq.labelKey.String, lq.valueKey.String, lq.unit.String)
		if err != nil {
			return err
		}
		queryID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE metrix_rules SET query_id = ? WHERE node_id = ?", queryID, lq.nodeID); err != nil {
			return err
		}
	}

	return tx.Commit()
}

// rebuildNodesTable recreates metrix_nodes without the legacy query/value_key columns.
func rebuildNodesTable(db *sql.DB) error {
	// Disable foreign keys temporarily during table copy/drop
	if _, err := db.Exec("PRAGMA foreign_keys = OFF"); err != nil {
		return fmt.Errorf("failed to disable foreign keys: %w", err)
	}

	tx, err := db.Begin()
	if err != nil {
		return err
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
		return fmt.Errorf("failed to create metrix_nodes_new: %w", err)
	}

	if _, err := tx.Exec(`INSERT INTO metrix_nodes_new (id, dashboard_id, datasource_id, slug, type, title, label_position, color_mode, scale_content, hide_value, hide_threshold_cols, compact, refresh_interval, x, y, w, h, weight)
		SELECT id, dashboard_id, datasource_id, slug, type, title, label_position, color_mode, scale_content, hide_value, hide_threshold_cols, compact, refresh_interval, x, y, w, h, weight FROM metrix_nodes`); err != nil {
		return fmt.Errorf("failed to copy data to metrix_nodes_new: %w", err)
	}

	if _, err := tx.Exec("DROP TABLE metrix_nodes"); err != nil {
		return fmt.Errorf("failed to drop old metrix_nodes: %w", err)
	}

	if _, err := tx.Exec("ALTER TABLE metrix_nodes_new RENAME TO metrix_nodes"); err != nil {
		return fmt.Errorf("failed to rename metrix_nodes_new: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return err
	}

	if _, err := db.Exec("PRAGMA foreign_keys = ON"); err != nil {
		return fmt.Errorf("failed to re-enable foreign keys: %w", err)
	}
	return nil
}

// Checkpoint copies the WAL back into the database file and truncates it.
// SQLite reports a blocked checkpoint in its result row, not as an error.
func (s *Store) Checkpoint() error {
	var busy, logFrames, checkpointed int
	if err := s.write.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logFrames, &checkpointed); err != nil {
		return fmt.Errorf("wal checkpoint: %w", err)
	}
	if busy != 0 {
		return fmt.Errorf("wal checkpoint blocked: %d of %d frames checkpointed", checkpointed, logFrames)
	}
	return nil
}

// Close closes the read pool, checkpoints the WAL, then closes the write pool.
func (s *Store) Close() error {
	readErr := s.read.Close()
	if readErr != nil {
		readErr = fmt.Errorf("close sqlite reader: %w", readErr)
	}
	ckptErr := s.Checkpoint()
	writeErr := s.write.Close()
	if writeErr != nil {
		writeErr = fmt.Errorf("close sqlite writer: %w", writeErr)
	}
	return errors.Join(readErr, ckptErr, writeErr)
}

// --- Dashboard Methods ---

func (s *Store) GetAllDashboards() ([]model.Dashboard, error) {
	rows, err := s.read.Query("SELECT id, slug, name, refresh_interval, group_id, weight FROM metrix_dashboards ORDER BY weight ASC, id ASC")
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
	return dashes, rows.Err()
}

func (s *Store) GetDashboardBySlug(slug string) (model.Dashboard, error) {
	var d model.Dashboard
	var grpID sql.NullInt64
	err := s.read.QueryRow("SELECT id, slug, name, refresh_interval, group_id, weight FROM metrix_dashboards WHERE slug = ?", slug).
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
	_, err := s.write.Exec("INSERT INTO metrix_dashboards (slug, name, refresh_interval, group_id, weight) VALUES (?, ?, ?, ?, (SELECT IFNULL(MAX(weight), 0) + 1 FROM metrix_dashboards))",
		d.Slug, d.Name, d.RefreshInterval, grpID)
	return err
}

func (s *Store) DeleteDashboard(id int) error {
	_, err := s.write.Exec("DELETE FROM metrix_dashboards WHERE id = ?", id)
	return err
}

func (s *Store) GetDashboardByID(id int) (model.Dashboard, error) {
	var d model.Dashboard
	var grpID sql.NullInt64
	err := s.read.QueryRow("SELECT id, slug, name, refresh_interval, group_id, weight FROM metrix_dashboards WHERE id = ?", id).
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
	_, err := s.write.Exec("UPDATE metrix_dashboards SET slug = ?, name = ?, refresh_interval = ?, group_id = ?, weight = ? WHERE id = ?",
		d.Slug, d.Name, d.RefreshInterval, grpID, d.Weight, d.ID)
	return err
}

// --- Datasource Methods ---

func (s *Store) GetAllDatasources() ([]model.Datasource, error) {
	rows, err := s.read.Query("SELECT id, name, type, dsn FROM metrix_datasources")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []model.Datasource
	for rows.Next() {
		var ds model.Datasource
		if err := rows.Scan(&ds.ID, &ds.Name, &ds.Type, &ds.DSN); err != nil {
			return nil, err
		}
		list = append(list, ds)
	}
	return list, rows.Err()
}

// GetDatasourceByID loads a datasource, excluding its webhook payload.
func (s *Store) GetDatasourceByID(id int) (model.Datasource, error) {
	var ds model.Datasource
	err := s.read.QueryRow("SELECT id, name, type, dsn FROM metrix_datasources WHERE id = ?", id).
		Scan(&ds.ID, &ds.Name, &ds.Type, &ds.DSN)
	return ds, err
}

// GetDatasourceByName loads a datasource, excluding its webhook payload.
func (s *Store) GetDatasourceByName(name string) (model.Datasource, error) {
	var ds model.Datasource
	err := s.read.QueryRow("SELECT id, name, type, dsn FROM metrix_datasources WHERE name = ?", name).
		Scan(&ds.ID, &ds.Name, &ds.Type, &ds.DSN)
	return ds, err
}

// GetWebhookPayload returns the last payload stored for a webhook datasource.
func (s *Store) GetWebhookPayload(id int) (string, error) {
	var payload string
	err := s.read.QueryRow("SELECT IFNULL(last_payload, '') FROM metrix_datasources WHERE id = ?", id).Scan(&payload)
	return payload, err
}

func (s *Store) CreateDatasource(ds model.Datasource) error {
	_, err := s.write.Exec("INSERT INTO metrix_datasources (name, type, dsn, last_payload) VALUES (?, ?, ?, ?)",
		ds.Name, ds.Type, ds.DSN, ds.LastPayload)
	return err
}

func (s *Store) UpdateDatasource(ds model.Datasource) error {
	_, err := s.write.Exec("UPDATE metrix_datasources SET name = ?, type = ?, dsn = ? WHERE id = ?",
		ds.Name, ds.Type, ds.DSN, ds.ID)
	return err
}

func (s *Store) UpdateWebhookPayload(id int, payload string) error {
	_, err := s.write.Exec("UPDATE metrix_datasources SET last_payload = ? WHERE id = ?", payload, id)
	return err
}

func (s *Store) DeleteDatasource(id int) error {
	_, err := s.write.Exec("DELETE FROM metrix_datasources WHERE id = ?", id)
	return err
}

// queryer is satisfied by *sql.DB and *sql.Tx.
type queryer interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

// readSnapshot runs fn inside a read-only transaction on the read pool, so
// multi-statement reads see one consistent WAL snapshot.
func (s *Store) readSnapshot(fn func(tx *sql.Tx) error) error {
	tx, err := s.read.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// GetNodeByID loads a node with its queries and rules from one snapshot.
func (s *Store) GetNodeByID(id int) (model.Node, error) {
	var n model.Node
	err := s.readSnapshot(func(tx *sql.Tx) error {
		var err error
		n, err = getNodeByID(tx, id)
		return err
	})
	return n, err
}

func getNodeByID(q queryer, id int) (model.Node, error) {
	var n model.Node
	var dsID sql.NullInt64
	err := q.QueryRow(`SELECT id, dashboard_id, datasource_id, slug, type, title, label_position, color_mode, scale_content, hide_value, hide_threshold_cols, compact, refresh_interval, x, y, w, h, weight
		FROM metrix_nodes WHERE id = ?`, id).
		Scan(&n.ID, &n.DashboardID, &dsID, &n.Slug, &n.Type, &n.Title, &n.LabelPosition, &n.ColorMode, &n.ScaleContent, &n.HideValue, &n.HideThresholdCols, &n.Compact, &n.RefreshInterval, &n.X, &n.Y, &n.W, &n.H, &n.Weight)

	if err != nil {
		return n, err
	}
	if dsID.Valid {
		n.DatasourceID = int(dsID.Int64)
	}
	queries, err := loadQueries(q, "q.node_id = ?", n.ID)
	if err != nil {
		return n, err
	}
	n.Queries = queries[n.ID]
	return n, nil
}

// GetNodesByDashboard loads a dashboard's nodes with their queries and rules from one snapshot.
func (s *Store) GetNodesByDashboard(dashboardID int) ([]model.Node, error) {
	var nodes []model.Node
	err := s.readSnapshot(func(tx *sql.Tx) error {
		var err error
		nodes, err = getNodesByDashboard(tx, dashboardID)
		return err
	})
	return nodes, err
}

func getNodesByDashboard(q queryer, dashboardID int) ([]model.Node, error) {
	rows, err := q.Query(`SELECT id, dashboard_id, datasource_id, slug, type, title, label_position, color_mode, scale_content, hide_value, hide_threshold_cols, compact, refresh_interval, x, y, w, h, weight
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	queries, err := loadQueries(q, "q.node_id IN (SELECT id FROM metrix_nodes WHERE dashboard_id = ?)", dashboardID)
	if err != nil {
		return nil, err
	}
	for i := range nodes {
		nodes[i].Queries = queries[nodes[i].ID]
	}

	return nodes, nil
}

func (s *Store) CreateNode(n model.Node) error {
	tx, err := s.write.Begin()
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
	tx, err := s.write.Begin()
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
	_, err := s.write.Exec("UPDATE metrix_nodes SET x = ?, y = ?, w = ?, h = ?, weight = ? WHERE id = ?", x, y, w, h, weight, id)
	return err
}

func (s *Store) DeleteNode(id int) error {
	_, err := s.write.Exec("DELETE FROM metrix_nodes WHERE id = ?", id)
	return err
}

// --- Query Methods ---

// loadQueries returns queries with their rules, keyed by node id.
// nodeFilter is a condition on metrix_node_queries aliased as q.
func loadQueries(qr queryer, nodeFilter string, arg interface{}) (map[int][]model.NodeQuery, error) {
	rows, err := qr.Query(`SELECT q.id, q.node_id, q.query, q.label_key, q.custom_label, q.value_key, q.unit, q.weight
		FROM metrix_node_queries q WHERE `+nodeFilter+` ORDER BY q.weight ASC, q.id ASC`, arg)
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	rules, err := loadRules(qr, nodeFilter, arg)
	if err != nil {
		return nil, err
	}

	byNode := make(map[int][]model.NodeQuery)
	for _, q := range queries {
		q.Rules = rules[q.ID]
		byNode[q.NodeID] = append(byNode[q.NodeID], q)
	}
	return byNode, nil
}

// --- Rule Methods ---

// loadRules returns rules for the queries matched by nodeFilter, keyed by query id.
func loadRules(qr queryer, nodeFilter string, arg interface{}) (map[int][]model.Rule, error) {
	rows, err := qr.Query(`SELECT r.id, r.query_id, r.property, r.operator, r.value, r.state
		FROM metrix_rules r JOIN metrix_node_queries q ON q.id = r.query_id
		WHERE `+nodeFilter+` ORDER BY r.id ASC`, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	rules := make(map[int][]model.Rule)
	for rows.Next() {
		var r model.Rule
		var prop sql.NullString
		if err := rows.Scan(&r.ID, &r.QueryID, &prop, &r.Operator, &r.Value, &r.State); err != nil {
			return nil, err
		}
		if prop.Valid {
			r.Property = prop.String
		}
		rules[r.QueryID] = append(rules[r.QueryID], r)
	}
	return rules, rows.Err()
}

// --- Dashboard Group Methods ---

func (s *Store) GetAllDashboardGroups() ([]model.DashboardGroup, error) {
	rows, err := s.read.Query("SELECT id, name, weight FROM metrix_dashboard_groups ORDER BY weight ASC, id ASC")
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
	return groups, rows.Err()
}

func (s *Store) CreateDashboardGroup(name string) error {
	_, err := s.write.Exec("INSERT INTO metrix_dashboard_groups (name, weight) VALUES (?, (SELECT IFNULL(MAX(weight), 0) + 1 FROM metrix_dashboard_groups))", name)
	return err
}

func (s *Store) DeleteDashboardGroup(id int) error {
	_, err := s.write.Exec("DELETE FROM metrix_dashboard_groups WHERE id = ?", id)
	return err
}

func (s *Store) UpdateDashboardGroup(id int, name string, weight int) error {
	_, err := s.write.Exec("UPDATE metrix_dashboard_groups SET name = ?, weight = ? WHERE id = ?", name, weight, id)
	return err
}

// SwapDashboardWeights exchanges the sort weights of two dashboards atomically.
func (s *Store) SwapDashboardWeights(a, b int) error {
	return s.swapWeights("metrix_dashboards", a, b)
}

// SwapDashboardGroupWeights exchanges the sort weights of two dashboard groups atomically.
func (s *Store) SwapDashboardGroupWeights(a, b int) error {
	return s.swapWeights("metrix_dashboard_groups", a, b)
}

func (s *Store) swapWeights(table string, a, b int) error {
	tx, err := s.write.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var wa, wb int
	if err := tx.QueryRow("SELECT weight FROM "+table+" WHERE id = ?", a).Scan(&wa); err != nil {
		return err
	}
	if err := tx.QueryRow("SELECT weight FROM "+table+" WHERE id = ?", b).Scan(&wb); err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE "+table+" SET weight = ? WHERE id = ?", wb, a); err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE "+table+" SET weight = ? WHERE id = ?", wa, b); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) UpdateDashboardGroupAssociation(dashID int, groupID *int, weight int) error {
	var grpVal interface{}
	if groupID != nil && *groupID > 0 {
		grpVal = *groupID
	} else {
		grpVal = nil
	}
	_, err := s.write.Exec("UPDATE metrix_dashboards SET group_id = ?, weight = ? WHERE id = ?", grpVal, weight, dashID)
	return err
}

func (s *Store) CloneDashboard(id int, newName string, newSlug string) error {
	tx, err := s.write.Begin()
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
		oldID     int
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
	if err := rows.Err(); err != nil {
		return err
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
		if err := qrows.Err(); err != nil {
			qrows.Close()
			return err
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
			if err := rrows.Err(); err != nil {
				rrows.Close()
				return err
			}
			rrows.Close()
		}
	}

	return tx.Commit()
}

func (s *Store) GetDashboardExportData(dashboardID int) (string, error) {
	var dash model.Dashboard
	var nodes []model.Node
	err := s.readSnapshot(func(tx *sql.Tx) error {
		var grpID sql.NullInt64
		if err := tx.QueryRow("SELECT id, slug, name, refresh_interval, group_id, weight FROM metrix_dashboards WHERE id = ?", dashboardID).
			Scan(&dash.ID, &dash.Slug, &dash.Name, &dash.RefreshInterval, &grpID, &dash.Weight); err != nil {
			return err
		}
		// Fetch all nodes, with their queries and rules
		var err error
		nodes, err = getNodesByDashboard(tx, dashboardID)
		return err
	})
	if err != nil {
		return "", err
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

// legacyExportKeys maps capitalized keys from older exports to current names.
var legacyExportKeys = map[string]string{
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

// normalizeLegacyKeys renames legacy object keys in a decoded JSON value. Values are untouched.
func normalizeLegacyKeys(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(t))
		for k, val := range t {
			if nk, ok := legacyExportKeys[k]; ok {
				if _, exists := t[nk]; exists {
					continue // current key wins
				}
				k = nk
			}
			out[k] = normalizeLegacyKeys(val)
		}
		return out
	case []interface{}:
		for i := range t {
			t[i] = normalizeLegacyKeys(t[i])
		}
		return t
	}
	return v
}

func (s *Store) ImportDashboardData(jsonData string) error {
	// Normalize legacy capitalized JSON keys for backward compatibility
	var raw interface{}
	dec := json.NewDecoder(strings.NewReader(jsonData))
	dec.UseNumber()
	if err := dec.Decode(&raw); err != nil {
		return fmt.Errorf("invalid json: %w", err)
	}
	normalized, err := json.Marshal(normalizeLegacyKeys(raw))
	if err != nil {
		return fmt.Errorf("invalid json: %w", err)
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
	if err := json.Unmarshal(normalized, &exp); err != nil {
		return fmt.Errorf("invalid json: %w", err)
	}

	tx, err := s.write.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Generate a unique slug for the imported dashboard
	baseSlug := util.Slugify(exp.Name)
	if baseSlug == "" {
		baseSlug = "imported"
	}
	slug := baseSlug
	count := 1
	for {
		var exists int
		if err := tx.QueryRow("SELECT COUNT(*) FROM metrix_dashboards WHERE slug = ?", slug).Scan(&exists); err != nil {
			return err
		}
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
			if err := tx.QueryRow("SELECT COUNT(*) FROM metrix_nodes WHERE slug = ?", clonedNodeSlug).Scan(&nexists); err != nil {
				return err
			}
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

-- Metrix System Schema
-- Primary configuration store for dashboards and telemetry nodes.

PRAGMA foreign_keys = ON;

CREATE TABLE IF NOT EXISTS metrix_dashboard_groups (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    weight INTEGER DEFAULT 0
);

CREATE TABLE IF NOT EXISTS metrix_dashboards (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    slug TEXT UNIQUE NOT NULL,
    name TEXT NOT NULL,
    refresh_interval INTEGER DEFAULT 30, -- seconds
    group_id INTEGER,
    weight INTEGER DEFAULT 0,
    FOREIGN KEY (group_id) REFERENCES metrix_dashboard_groups(id) ON DELETE SET NULL
);

CREATE TABLE IF NOT EXISTS metrix_datasources (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT UNIQUE NOT NULL,
    type TEXT NOT NULL,       -- 'mysql', 'influxdb', 'json_api', 'webhook'
    dsn TEXT NOT NULL,        -- DSN, URL, or endpoint configuration
    last_payload TEXT         -- Stores the latest webhook payload
);

CREATE TABLE IF NOT EXISTS metrix_nodes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    dashboard_id INTEGER NOT NULL,
    datasource_id INTEGER,    -- Link to external datasource
    slug TEXT UNIQUE NOT NULL,
    type TEXT NOT NULL,       -- 'status' or 'table'
    title TEXT NOT NULL,
    label_position TEXT DEFAULT 'above',
    color_mode TEXT DEFAULT 'text', -- 'text' or 'background'
    scale_content INTEGER DEFAULT 0, -- Boolean (0 or 1)
    hide_value INTEGER DEFAULT 0,    -- Boolean (0 or 1)
    hide_threshold_cols INTEGER DEFAULT 0, -- Boolean (0 or 1)
    compact INTEGER DEFAULT 0,             -- Boolean (0 or 1)
    refresh_interval INTEGER DEFAULT 0, -- seconds
    x INTEGER DEFAULT 0,
    y INTEGER DEFAULT 0,
    w INTEGER DEFAULT 48,
    h INTEGER DEFAULT 24,
    weight INTEGER DEFAULT 0,
    FOREIGN KEY (dashboard_id) REFERENCES metrix_dashboards(id) ON DELETE CASCADE,
    FOREIGN KEY (datasource_id) REFERENCES metrix_datasources(id) ON DELETE SET NULL
);

CREATE TABLE IF NOT EXISTS metrix_node_queries (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    node_id INTEGER NOT NULL,
    query TEXT NOT NULL,
    label_key TEXT,
    custom_label TEXT,
    value_key TEXT NOT NULL,
    unit TEXT,
    weight INTEGER DEFAULT 0,
    FOREIGN KEY (node_id) REFERENCES metrix_nodes(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS metrix_rules (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    node_id INTEGER,
    query_id INTEGER,
    property TEXT,            -- optional: specific key to evaluate
    operator TEXT NOT NULL,   -- ==, !=, >, <, >=, <=, contains, empty
    value TEXT NOT NULL,      -- comparison target
    state TEXT NOT NULL,      -- CSS class: 'success', 'warning', 'danger'
    FOREIGN KEY (node_id) REFERENCES metrix_nodes(id) ON DELETE CASCADE,
    FOREIGN KEY (query_id) REFERENCES metrix_node_queries(id) ON DELETE CASCADE
);


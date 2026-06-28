package provider

import (
	"database/sql"
	"fmt"

	_ "github.com/go-sql-driver/mysql"
)

// SQLProvider implements the Provider interface for SQL databases.
type SQLProvider struct {
	db *sql.DB
}

// Close closes the underlying MySQL database connection.
func (p *SQLProvider) Close() error {
	if p.db != nil {
		return p.db.Close()
	}
	return nil
}

// NewSQLProvider initializes a new connection to a MariaDB/MySQL instance.
func NewSQLProvider(dsn string) (*SQLProvider, error) {
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}

	// Basic pooling for the external provider
	db.SetMaxOpenConns(10)

	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("could not connect to data provider: %v", err)
	}

	return &SQLProvider{db: db}, nil
}

// Fetch executes the query and dynamically maps columns into a slice of Results.
func (p *SQLProvider) Fetch(query string) ([]Result, error) {
	rows, err := p.db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}

	var results []Result

	for rows.Next() {
		// Create a slice of interface{} to hold the row data
		columns := make([]interface{}, len(cols))
		columnPointers := make([]interface{}, len(cols))
		for i := range columns {
			columnPointers[i] = &columns[i]
		}

		if err := rows.Scan(columnPointers...); err != nil {
			return nil, err
		}

		// --- UPDATED: Map to an ordered Result slice ---
		var row Result
		for i, colName := range cols {
			val := columns[i]

			// Convert raw bytes to string for consistent template rendering
			if b, ok := val.([]byte); ok {
				val = string(b)
			}

			row = append(row, Entry{
				Key:   colName,
				Value: val,
			})
		}

		results = append(results, row)
	}

	return results, nil
}

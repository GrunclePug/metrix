package provider

import (
	"context"
	"database/sql"
	"fmt"
	"time"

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
func NewSQLProvider(ctx context.Context, dsn string) (*SQLProvider, error) {
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}

	// Basic pooling; recycle connections before MySQL's wait_timeout closes them.
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(3 * time.Minute)
	db.SetConnMaxIdleTime(time.Minute)

	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("could not connect to data provider: %w", err)
	}

	return &SQLProvider{db: db}, nil
}

// Fetch executes the query and dynamically maps columns into a slice of Results.
func (p *SQLProvider) Fetch(ctx context.Context, query string) ([]Result, error) {
	rows, err := p.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}

	// Scan buffers are reused across rows; values are copied out per row.
	columns := make([]interface{}, len(cols))
	columnPointers := make([]interface{}, len(cols))
	for i := range columns {
		columnPointers[i] = &columns[i]
	}

	var results []Result

	for rows.Next() {
		if err := rows.Scan(columnPointers...); err != nil {
			return nil, err
		}

		row := make(Result, len(cols))
		for i, colName := range cols {
			val := columns[i]

			// Convert raw bytes to string for consistent template rendering
			if b, ok := val.([]byte); ok {
				val = string(b)
			}

			row[i] = Entry{
				Key:   colName,
				Value: val,
			}
		}

		results = append(results, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return results, nil
}

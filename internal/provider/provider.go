package provider

import (
	"context"
	"fmt"
	"io"
)

const (
	// maxResponseBytes caps the size of an upstream response body.
	maxResponseBytes = 10 << 20
	// maxErrorBodyBytes caps how much of an upstream error body is included in errors.
	maxErrorBodyBytes = 4 << 10
)

// Entry represents a single column in a result row, maintaining order.
type Entry struct {
	Key   string
	Value interface{}
}

// Result is now a slice of Entries, preserving column order from the SQL query.
type Result []Entry

// Provider defines the contract for any external data source.
type Provider interface {
	Fetch(ctx context.Context, query string) ([]Result, error)
}

// readLimited reads r to EOF, failing if it holds more than limit bytes.
func readLimited(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("upstream response exceeds %d bytes", limit)
	}
	return b, nil
}

// readErrorBody returns the start of an upstream error body.
func readErrorBody(r io.Reader) string {
	b, _ := io.ReadAll(io.LimitReader(r, maxErrorBodyBytes))
	return string(b)
}

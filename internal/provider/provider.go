package provider

// Entry represents a single column in a result row, maintaining order.
type Entry struct {
	Key   string
	Value interface{}
}

// Result is now a slice of Entries, preserving column order from the SQL query.
type Result []Entry

// Provider defines the contract for any external data source.
type Provider interface {
	Fetch(query string) ([]Result, error)
}

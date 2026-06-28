package provider

import (
	"fmt"
	"io"
	"sync"
)

type Registry struct {
	mu    sync.Mutex
	cache map[int]cachedEntry
}

type cachedEntry struct {
	provider Provider
	dsn      string
	pType    string
}

func NewRegistry() *Registry {
	return &Registry{
		cache: make(map[int]cachedEntry),
	}
}

// Close closes all cached providers that implement io.Closer.
func (r *Registry) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, entry := range r.cache {
		if closer, ok := entry.provider.(io.Closer); ok {
			_ = closer.Close()
		}
	}
	r.cache = make(map[int]cachedEntry)
}

// Remove closes and evicts a provider from the cache.
func (r *Registry) Remove(id int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if entry, ok := r.cache[id]; ok {
		if closer, ok := entry.provider.(io.Closer); ok {
			_ = closer.Close()
		}
		delete(r.cache, id)
	}
}

// Get retrieves the provider from cache or creates a new one if it's missing or changed.
func (r *Registry) Get(id int, pType string, dsn string, lastPayload string) (Provider, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.cache[id]
	if ok && entry.pType == pType && entry.dsn == dsn {
		return entry.provider, nil
	}

	// Configuration changed or first time loading. Clean up old if any.
	if ok {
		if closer, ok := entry.provider.(io.Closer); ok {
			_ = closer.Close()
		}
		delete(r.cache, id)
	}

	p, err := NewProvider(pType, dsn, lastPayload)
	if err != nil {
		return nil, err
	}

	r.cache[id] = cachedEntry{
		provider: p,
		dsn:      dsn,
		pType:    pType,
	}
	return p, nil
}

// NewProvider is a factory to construct a Provider of a specific type.
func NewProvider(pType, dsn, lastPayload string) (Provider, error) {
	switch pType {
	case "mysql":
		return NewSQLProvider(dsn)
	case "influxdb":
		return NewInfluxProvider(dsn)
	case "json_api":
		return NewJSONAPIProvider(dsn)
	case "webhook":
		return NewWebhookProvider(lastPayload)
	default:
		return nil, fmt.Errorf("unknown provider type: %s", pType)
	}
}

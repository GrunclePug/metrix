package provider

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"
)

const (
	// initTimeout bounds provider creation, e.g. dialing MySQL.
	initTimeout = 5 * time.Second
	// initBackoff is how long a failed creation is cached before retrying.
	initBackoff = 15 * time.Second
)

type Registry struct {
	mu    sync.Mutex
	cache map[int]*cachedEntry
}

// cachedEntry holds a provider or its creation error.
// provider, err and retryAt are set once, before ready is closed.
type cachedEntry struct {
	dsn      string
	pType    string
	ready    chan struct{}
	provider Provider
	err      error
	retryAt  time.Time
}

func (e *cachedEntry) isReady() bool {
	select {
	case <-e.ready:
		return true
	default:
		return false
	}
}

// close releases the provider, waiting in the background if creation is in flight.
func (e *cachedEntry) close() {
	if e.isReady() {
		closeProvider(e.provider)
		return
	}
	go func() {
		<-e.ready
		closeProvider(e.provider)
	}()
}

func closeProvider(p Provider) {
	if closer, ok := p.(io.Closer); ok {
		_ = closer.Close()
	}
}

func NewRegistry() *Registry {
	return &Registry{
		cache: make(map[int]*cachedEntry),
	}
}

// Close closes all cached providers that implement io.Closer.
func (r *Registry) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, entry := range r.cache {
		entry.close()
	}
	r.cache = make(map[int]*cachedEntry)
}

// Remove closes and evicts a provider from the cache.
func (r *Registry) Remove(id int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if entry, ok := r.cache[id]; ok {
		entry.close()
		delete(r.cache, id)
	}
}

// Get retrieves the provider from cache or creates a new one if it's missing or changed.
// Concurrent callers for the same id share one creation attempt, made outside the lock.
// loadPayload is only called when creating a webhook provider.
func (r *Registry) Get(ctx context.Context, id int, pType string, dsn string, loadPayload func() (string, error)) (Provider, error) {
	r.mu.Lock()
	entry, ok := r.cache[id]
	if ok && (entry.pType != pType || entry.dsn != dsn) {
		// Configuration changed. Clean up old.
		entry.close()
		delete(r.cache, id)
		ok = false
	}
	if ok && entry.isReady() && entry.err != nil && time.Now().After(entry.retryAt) {
		delete(r.cache, id)
		ok = false
	}
	if !ok {
		entry = &cachedEntry{dsn: dsn, pType: pType, ready: make(chan struct{})}
		r.cache[id] = entry
		r.mu.Unlock()

		// Detach from the caller so a cancelled request doesn't fail the shared attempt.
		initCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), initTimeout)
		p, err := NewProvider(initCtx, pType, dsn, loadPayload)
		cancel()
		if err != nil {
			p = nil // avoid caching a typed nil
			entry.retryAt = time.Now().Add(initBackoff)
		}
		entry.provider, entry.err = p, err
		close(entry.ready)
		return entry.provider, entry.err
	}
	r.mu.Unlock()

	select {
	case <-entry.ready:
		return entry.provider, entry.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// NewProvider is a factory to construct a Provider of a specific type.
func NewProvider(ctx context.Context, pType, dsn string, loadPayload func() (string, error)) (Provider, error) {
	switch pType {
	case "mysql":
		return NewSQLProvider(ctx, dsn)
	case "influxdb":
		return NewInfluxProvider(dsn)
	case "json_api":
		return NewJSONAPIProvider(dsn)
	case "webhook":
		payload := ""
		if loadPayload != nil {
			var err error
			if payload, err = loadPayload(); err != nil {
				return nil, fmt.Errorf("failed to load webhook payload: %w", err)
			}
		}
		return NewWebhookProvider(payload)
	default:
		return nil, fmt.Errorf("unknown provider type: %s", pType)
	}
}

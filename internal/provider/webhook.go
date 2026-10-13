package provider

import (
	"context"
	"sync"
)

// WebhookProvider serves the latest payload pushed to a webhook datasource, parsed once on arrival.
type WebhookProvider struct {
	mu      sync.RWMutex
	results []Result
	err     error
}

func NewWebhookProvider(initialPayload string) (*WebhookProvider, error) {
	p := &WebhookProvider{}
	p.SetPayload(initialPayload)
	return p, nil
}

func (p *WebhookProvider) SetPayload(payload string) {
	var results []Result
	var err error
	// An empty payload yields no rows and no error so the tile renders empty state cleanly
	if payload != "" {
		results, err = ParseJSONToResults([]byte(payload))
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.results = results
	p.err = err
}

// Fetch returns the parsed payload. The result is shared and must not be modified.
func (p *WebhookProvider) Fetch(ctx context.Context, query string) ([]Result, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.results, p.err
}

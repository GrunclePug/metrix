package provider

import (
	"sync"
)

type WebhookProvider struct {
	mu          sync.RWMutex
	lastPayload string
}

func NewWebhookProvider(initialPayload string) (*WebhookProvider, error) {
	return &WebhookProvider{
		lastPayload: initialPayload,
	}, nil
}

func (p *WebhookProvider) SetPayload(payload string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastPayload = payload
}

func (p *WebhookProvider) Fetch(query string) ([]Result, error) {
	p.mu.RLock()
	payload := p.lastPayload
	p.mu.RUnlock()

	if payload == "" {
		return nil, nil // Return empty, no error so the tile renders empty state cleanly
	}

	return ParseJSONToResults([]byte(payload))
}

package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestJSONAPIProvider_Fetch(t *testing.T) {
	// Mock response from Specula API
	mockResponse := `[
  {
    "host": "dns.example.com",
    "name": "Google DNS",
    "groups": [
      "dns",
      "public"
    ],
    "up": true,
    "loss": 0,
    "status": "healthy",
    "rtt": 12543000,
    "last_check": "2026-06-26T17:55:00-07:00"
  }
]`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/status" {
			t.Errorf("expected path /api/v1/status, got %s", r.URL.Path)
		}
		if r.URL.Query().Get("group") != "core" {
			t.Errorf("expected query param group=core, got %s", r.URL.Query().Get("group"))
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(mockResponse))
	}))
	defer server.Close()

	provider, err := NewJSONAPIProvider(server.URL)
	if err != nil {
		t.Fatalf("failed to create provider: %v", err)
	}

	results, err := provider.Fetch(context.Background(), "/api/v1/status?group=core")
	if err != nil {
		t.Fatalf("Fetch failed: %v", err)
	}

	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}

	row := results[0]
	foundStatus := false
	foundName := false
	for _, entry := range row {
		if entry.Key == "status" {
			foundStatus = true
			if entry.Value != "healthy" {
				t.Errorf("expected status 'healthy', got %v", entry.Value)
			}
		}
		if entry.Key == "name" {
			foundName = true
			if entry.Value != "Google DNS" {
				t.Errorf("expected name 'Google DNS', got %v", entry.Value)
			}
		}
	}

	if !foundStatus {
		t.Error("status field not found in results")
	}
	if !foundName {
		t.Error("name field not found in results")
	}
}

func TestJSONAPIProvider_NestedObject(t *testing.T) {
	mockResponse := `{
		"data": [
			{"id": 1, "status": "ok"}
		]
	}`

	results, err := ParseJSONToResults([]byte(mockResponse))
	if err != nil {
		t.Fatalf("failed to parse: %v", err)
	}

	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}

	foundStatus := false
	for _, entry := range results[0] {
		if entry.Key == "status" && entry.Value == "ok" {
			foundStatus = true
		}
	}
	if !foundStatus {
		t.Error("failed to parse nested array from 'data' key")
	}
}

package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

type JSONAPIProvider struct {
	baseURL string
	client  *http.Client
}

func NewJSONAPIProvider(dsn string) (*JSONAPIProvider, error) {
	return &JSONAPIProvider{
		baseURL: dsn,
		client:  &http.Client{Timeout: 10 * time.Second},
	}, nil
}

func (p *JSONAPIProvider) Fetch(ctx context.Context, query string) ([]Result, error) {
	fullURL := p.baseURL
	if query != "" {
		if strings.HasPrefix(query, "http://") || strings.HasPrefix(query, "https://") {
			fullURL = query
		} else {
			if strings.HasPrefix(query, "?") || strings.HasPrefix(query, "&") {
				fullURL += query
			} else {
				if !strings.HasSuffix(fullURL, "/") && !strings.HasPrefix(query, "/") {
					fullURL += "/"
				}
				fullURL += query
			}
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("JSON API query failed: %s - %s", resp.Status, readErrorBody(resp.Body))
	}

	bodyBytes, err := readLimited(resp.Body, maxResponseBytes)
	if err != nil {
		return nil, err
	}

	return ParseJSONToResults(bodyBytes)
}

func ParseJSONToResults(bodyBytes []byte) ([]Result, error) {
	var v interface{}
	dec := json.NewDecoder(bytes.NewReader(bodyBytes))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("failed to parse JSON response as object or array")
	}

	switch t := v.(type) {
	case nil:
		return nil, nil
	case []interface{}:
		// Array of objects
		if maps, ok := asObjects(t); ok {
			return convertMapsToResults(maps), nil
		}
	case map[string]interface{}:
		// Look for common keys that might contain lists of data
		for _, key := range []string{"data", "results", "items", "metrics"} {
			val, ok := t[key]
			if !ok {
				continue
			}
			if val == nil {
				return nil, nil
			}
			if arr, ok := val.([]interface{}); ok {
				if maps, ok := asObjects(arr); ok {
					return convertMapsToResults(maps), nil
				}
			}
		}

		// Fallback: return the object itself as a single-row result
		return convertMapsToResults([]map[string]interface{}{t}), nil
	}

	return nil, fmt.Errorf("failed to parse JSON response as object or array")
}

// asObjects reports whether every element of arr is a JSON object (or null) and returns them.
func asObjects(arr []interface{}) ([]map[string]interface{}, bool) {
	maps := make([]map[string]interface{}, len(arr))
	for i, el := range arr {
		if el == nil {
			continue
		}
		m, ok := el.(map[string]interface{})
		if !ok {
			return nil, false
		}
		maps[i] = m
	}
	return maps, true
}

func convertMapsToResults(maps []map[string]interface{}) []Result {
	results := make([]Result, 0, len(maps))
	for _, m := range maps {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		row := make(Result, 0, len(keys))
		for _, k := range keys {
			val := m[k]
			if val != nil {
				switch v := val.(type) {
				case map[string]interface{}, []interface{}:
					if b, err := json.Marshal(v); err == nil {
						val = string(b)
					}
				}
			}
			row = append(row, Entry{
				Key:   k,
				Value: val,
			})
		}
		results = append(results, row)
	}
	return results
}

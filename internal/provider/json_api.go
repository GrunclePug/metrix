package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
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

func (p *JSONAPIProvider) Fetch(query string) ([]Result, error) {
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

	req, err := http.NewRequest("GET", fullURL, nil)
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
		bodyBytes, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("JSON API query failed: %s - %s", resp.Status, string(bodyBytes))
	}

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	return ParseJSONToResults(bodyBytes)
}

func ParseJSONToResults(bodyBytes []byte) ([]Result, error) {
	// Try parsing as array of objects first
	var arr []map[string]interface{}
	dec := json.NewDecoder(bytes.NewReader(bodyBytes))
	dec.UseNumber()
	if err := dec.Decode(&arr); err == nil {
		return convertMapsToResults(arr), nil
	}

	// Try parsing as a single object
	var obj map[string]interface{}
	dec2 := json.NewDecoder(bytes.NewReader(bodyBytes))
	dec2.UseNumber()
	if err := dec2.Decode(&obj); err == nil {
		// Look for common keys that might contain lists of data
		for _, key := range []string{"data", "results", "items", "metrics"} {
			if val, ok := obj[key]; ok {
				if subArrBytes, err := json.Marshal(val); err == nil {
					var subArr []map[string]interface{}
					decSub := json.NewDecoder(bytes.NewReader(subArrBytes))
					decSub.UseNumber()
					if err := decSub.Decode(&subArr); err == nil {
						return convertMapsToResults(subArr), nil
					}
				}
			}
		}

		// Fallback: return the object itself as a single-row result
		return convertMapsToResults([]map[string]interface{}{obj}), nil
	}

	return nil, fmt.Errorf("failed to parse JSON response as object or array")
}

func convertMapsToResults(maps []map[string]interface{}) []Result {
	var results []Result
	for _, m := range maps {
		var row Result
		var keys []string
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)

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

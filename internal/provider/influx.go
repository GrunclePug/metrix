package provider

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type InfluxProvider struct {
	url    string
	org    string
	bucket string
	token  string
	client *http.Client
}

func NewInfluxProvider(dsn string) (*InfluxProvider, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return nil, fmt.Errorf("invalid influxdb DSN: %w", err)
	}
	org := u.Query().Get("org")
	bucket := u.Query().Get("bucket")
	token := u.Query().Get("token")

	cleanURL := fmt.Sprintf("%s://%s", u.Scheme, u.Host)

	return &InfluxProvider{
		url:    cleanURL,
		org:    org,
		bucket: bucket,
		token:  token,
		client: &http.Client{Timeout: 10 * time.Second},
	}, nil
}

func (p *InfluxProvider) Fetch(ctx context.Context, query string) ([]Result, error) {
	apiURL := fmt.Sprintf("%s/api/v2/query?org=%s", p.url, url.QueryEscape(p.org))

	payload := map[string]interface{}{
		"query": query,
		"type":  "flux",
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}

	req.Header.Set("Authorization", "Token "+p.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/csv")

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("influxdb query failed: %s - %s", resp.Status, readErrorBody(resp.Body))
	}

	respBody, err := readLimited(resp.Body, maxResponseBytes)
	if err != nil {
		return nil, err
	}

	reader := csv.NewReader(bytes.NewReader(respBody))
	reader.FieldsPerRecord = -1

	var results []Result
	var headers []string

	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if len(record) == 0 {
			continue
		}
		if strings.HasPrefix(record[0], "#") {
			continue
		}

		if headers == nil {
			headers = record
			continue
		}

		row := make(Result, 0, len(headers))
		for i, val := range record {
			if i >= len(headers) {
				break
			}
			colName := headers[i]
			if colName == "" {
				continue
			}
			row = append(row, Entry{
				Key:   colName,
				Value: val,
			})
		}
		results = append(results, row)
	}

	return results, nil
}

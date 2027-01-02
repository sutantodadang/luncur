package repositories

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

type HTTPHistoryRepository struct {
	Endpoint string
	Client   *http.Client
}

func (r *HTTPHistoryRepository) List(ctx context.Context, q Query) (Page, error) {
	if _, err := url.ParseRequestURI(r.Endpoint); err != nil || !strings.HasPrefix(r.Endpoint, "https://") {
		return Page{}, fmt.Errorf("trusted HTTPS history endpoint required")
	}
	u, err := url.Parse(r.Endpoint)
	if err != nil {
		return Page{}, err
	}
	vals := u.Query()
	vals.Set("namespace", q.Namespace)
	vals.Set("kind", q.Kind)
	vals.Set("limit", fmt.Sprint(q.Limit))
	if q.Cursor != "" {
		vals.Set("cursor", q.Cursor)
	}
	if q.From != "" {
		vals.Set("from", q.From)
	}
	if q.To != "" {
		vals.Set("to", q.To)
	}
	u.RawQuery = vals.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Page{}, err
	}
	client := r.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return Page{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Page{}, fmt.Errorf("history provider status %d", resp.StatusCode)
	}
	var page Page
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 4<<20)).Decode(&page); err != nil {
		return Page{}, err
	}
	return page, nil
}

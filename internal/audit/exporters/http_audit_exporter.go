// Package exporters contains external audit export providers.
package exporters

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/sutantodadang/luncur/internal/audit/services"
)

// HTTPAuditExporter posts one JSON audit record per request to a trusted
// collector endpoint. It sends metadata only, never credentials or request
// bodies.
type HTTPAuditExporter struct {
	client   *http.Client
	endpoint string
}

func NewHTTPAuditExporter(endpoint string, client *http.Client) (*HTTPAuditExporter, error) {
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Fragment != "" {
		return nil, fmt.Errorf("audit export URL must be an http(s) URL with a host and no userinfo")
	}
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	return &HTTPAuditExporter{client: client, endpoint: endpoint}, nil
}

func (e *HTTPAuditExporter) Export(ctx context.Context, record services.Record) error {
	payload, err := json.Marshal(map[string]string{
		"user_email": record.Email,
		"action":     record.Action,
		"target":     record.Target,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("audit export endpoint returned HTTP %d", resp.StatusCode)
	}
	return nil
}

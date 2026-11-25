// Package browser is the Go client for the Playwright browser service (browser-service/).
package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Error is a structured error from the browser service.
type Error struct {
	Status  int            `json:"status"`
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

func (e *Error) Error() string { return fmt.Sprintf("browser %s: %s", e.Code, e.Message) }

// Client talks to the browser service over localhost HTTP.
type Client struct {
	base   string
	http   *http.Client
	mu     sync.Mutex
	last   map[string]any
	lastAt time.Time
}

// New creates a client.
func New(base string) *Client {
	return &Client{base: strings.TrimRight(base, "/"), http: &http.Client{Timeout: 120 * time.Second}}
}

// Do POSTs a JSON body to path (e.g. "/v1/act") and returns the decoded JSON object.
func (c *Client) Do(ctx context.Context, path string, body any) (map[string]any, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.do(req)
}

func (c *Client) do(req *http.Request) (map[string]any, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, &Error{Status: 0, Code: "service_unreachable", Message: "browser service is not reachable at " + c.base + " (start it with `make browser`)"}
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, &Error{Status: resp.StatusCode, Code: "bad_response", Message: "invalid JSON from browser service"}
	}
	if resp.StatusCode >= 300 {
		e := &Error{Status: resp.StatusCode, Code: "error", Message: fmt.Sprint(out["message"])}
		if s, ok := out["code"].(string); ok {
			e.Code = s
		}
		if d, ok := out["details"].(map[string]any); ok {
			e.Details = d
		}
		return nil, e
	}
	return out, nil
}

// Health fetches service health. The result is cached for 1s to keep dashboard polling cheap.
func (c *Client) Health(ctx context.Context) (map[string]any, error) {
	c.mu.Lock()
	if c.last != nil && time.Since(c.lastAt) < time.Second {
		h := c.last
		c.mu.Unlock()
		return h, nil
	}
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/v1/health", nil)
	h, err := c.do(req)
	if err != nil {
		return map[string]any{"connected": false, "service": "unreachable", "error": err.Error()}, err
	}
	c.mu.Lock()
	c.last, c.lastAt = h, time.Now()
	c.mu.Unlock()
	return h, nil
}

// Metrics fetches browser-side latency metrics.
func (c *Client) Metrics(ctx context.Context) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/v1/metrics", nil)
	return c.do(req)
}

// Control sends pause|resume|stop|recover to the service.
func (c *Client) Control(ctx context.Context, op string) (map[string]any, error) {
	return c.Do(ctx, "/v1/control", map[string]string{"op": op})
}

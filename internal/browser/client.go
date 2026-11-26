// Package browser is the Go client for the Playwright browser service (browser-service/).
package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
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

	// Controller lease: APEX holds it so no other caller can drive the same browser while APEX runs.
	Owner       string
	leaseMu     sync.Mutex
	lease       string
	unsupported bool // the service predates leases (or is a test double): act without one
}

// New creates a client. Its lease owner is "apexd:<pid>" unless APEX_INSTANCE names this instance.
func New(base string) *Client {
	owner := os.Getenv("APEX_INSTANCE")
	if owner == "" {
		owner = fmt.Sprintf("apexd:%d", os.Getpid())
	}
	return &Client{base: strings.TrimRight(base, "/"), http: &http.Client{Timeout: 120 * time.Second}, Owner: owner}
}

// leaseToken returns the held lease, acquiring it on first use. "" means no lease (unsupported, or held by another
// controller, in which case the service refuses the action with controller_locked).
func (c *Client) leaseToken(ctx context.Context) string {
	c.leaseMu.Lock()
	defer c.leaseMu.Unlock()
	if c.unsupported || c.lease != "" {
		return c.lease
	}
	out, err := c.raw(ctx, "/v1/lease", map[string]any{"op": "acquire", "owner": c.Owner}, "")
	var be *Error
	if errors.As(err, &be) && (be.Status == 404 || be.Code == "not_found" || be.Code == "unknown") {
		c.unsupported = true
		return ""
	}
	if err == nil {
		c.lease, _ = out["token"].(string)
	}
	return c.lease
}

// Lease reports the held lease token ("" when none).
func (c *Client) Lease() string {
	c.leaseMu.Lock()
	defer c.leaseMu.Unlock()
	return c.lease
}

// Release gives the lease back (on shutdown) so another controller can take over at once.
func (c *Client) Release(ctx context.Context) {
	c.leaseMu.Lock()
	tok := c.lease
	c.lease = ""
	c.leaseMu.Unlock()
	if tok != "" {
		_, _ = c.raw(ctx, "/v1/lease", map[string]any{"op": "release", "token": tok}, "")
	}
}

// Do POSTs a JSON body to path (e.g. "/v1/act") and returns the decoded JSON object. It presents APEX's controller
// lease; if the lease expired (APEX was idle) it is re-acquired once, unless another controller has taken the browser.
func (c *Client) Do(ctx context.Context, path string, body any) (map[string]any, error) {
	tok := c.leaseToken(ctx)
	out, err := c.raw(ctx, path, body, tok)
	var be *Error
	if tok != "" && errors.As(err, &be) && be.Code == "controller_locked" {
		c.leaseMu.Lock()
		if c.lease == tok {
			c.lease = ""
		}
		c.leaseMu.Unlock()
		if again := c.leaseToken(ctx); again != "" && again != tok {
			return c.raw(ctx, path, body, again)
		}
	}
	return out, err
}

func (c *Client) raw(ctx context.Context, path string, body any, lease string) (map[string]any, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if lease != "" {
		req.Header.Set("X-Apex-Lease", lease)
	}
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

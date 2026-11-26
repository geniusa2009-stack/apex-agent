// Package apexclient is the stable Go client for the APEX REST + WebSocket API (v1).
// It has no dependency on APEX internals, so host applications can import it on its own.
package apexclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// Task mirrors the API task representation (fields host apps typically need).
type Task struct {
	ID          string          `json:"id"`
	Goal        string          `json:"goal"`
	Lang        string          `json:"lang"`
	Intent      string          `json:"intent"`
	State       string          `json:"state"`
	StateReason string          `json:"state_reason"`
	Result      string          `json:"result"`
	ResultMeta  json.RawMessage `json:"result_meta"`
	CreatedAt   string          `json:"created_at"`
	UpdatedAt   string          `json:"updated_at"`
	Steps       []Step          `json:"steps,omitempty"`
	// DisplayState refines State for UIs: "waiting" (blocked on a model call or queued) and "retrying" (backing off).
	DisplayState string    `json:"display_state,omitempty"`
	Activity     *Activity `json:"activity,omitempty"` // present while running
	DeadlineAt   string    `json:"deadline_at,omitempty"`
	HeartbeatAt  string    `json:"heartbeat_at,omitempty"`
}

// Activity says what a running task is doing right now, e.g. waiting on provider/model (attempt n).
type Activity struct {
	Phase    string `json:"phase"` // running|waiting|retrying
	Stage    string `json:"stage,omitempty"`
	Tool     string `json:"tool,omitempty"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	Attempt  int    `json:"attempt,omitempty"`
	Detail   string `json:"detail,omitempty"`
	Since    string `json:"since"`
}

// Step is a plan step.
type Step struct {
	Seq      int    `json:"seq"`
	Tool     string `json:"tool"`
	Purpose  string `json:"purpose"`
	Status   string `json:"status"`
	Attempts int    `json:"attempts"`
	Error    string `json:"error"`
}

// Terminal reports whether the task has finished.
func (t *Task) Terminal() bool {
	return t.State == "completed" || t.State == "failed" || t.State == "cancelled"
}

// Event is a live event from /api/v1/events.
type Event struct {
	Type   string         `json:"type"`
	TaskID string         `json:"task_id,omitempty"`
	Data   map[string]any `json:"data,omitempty"`
	At     time.Time      `json:"at"`
}

// Error is an API error envelope.
type Error struct {
	Status  int
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return fmt.Sprintf("apex %d %s: %s", e.Status, e.Code, e.Message) }

// Client calls the APEX API.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// New creates a client, e.g. New("http://127.0.0.1:7070", "").
func New(baseURL, token string) *Client {
	return &Client{BaseURL: strings.TrimRight(baseURL, "/"), Token: token, HTTP: &http.Client{Timeout: 15 * time.Minute}}
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+"/api/v1"+path, r)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		var env struct {
			Error Error `json:"error"`
		}
		_ = json.Unmarshal(data, &env)
		env.Error.Status = resp.StatusCode
		return &env.Error
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

// Chat submits a message and waits (server-side, up to timeout) for the answer.
func (c *Client) Chat(ctx context.Context, message, lang string, timeout time.Duration) (*Task, error) {
	var t Task
	err := c.do(ctx, http.MethodPost, "/chat", map[string]any{"message": message, "lang": lang, "timeout_s": int(timeout.Seconds())}, &t)
	return &t, err
}

// Submit creates an asynchronous task.
func (c *Client) Submit(ctx context.Context, goal, lang string) (*Task, error) {
	var t Task
	err := c.do(ctx, http.MethodPost, "/tasks", map[string]any{"goal": goal, "lang": lang}, &t)
	return &t, err
}

// Get fetches a task with steps.
func (c *Client) Get(ctx context.Context, id string) (*Task, error) {
	var t Task
	err := c.do(ctx, http.MethodGet, "/tasks/"+url.PathEscape(id), nil, &t)
	return &t, err
}

// Pause, Resume, Cancel, Approve and Reject control a task.
func (c *Client) Pause(ctx context.Context, id string) error   { return c.action(ctx, id, "pause") }
func (c *Client) Resume(ctx context.Context, id string) error  { return c.action(ctx, id, "resume") }
func (c *Client) Cancel(ctx context.Context, id string) error  { return c.action(ctx, id, "cancel") }
func (c *Client) Approve(ctx context.Context, id string) error { return c.action(ctx, id, "approve") }
func (c *Client) Reject(ctx context.Context, id string) error  { return c.action(ctx, id, "reject") }

func (c *Client) action(ctx context.Context, id, a string) error {
	return c.do(ctx, http.MethodPost, "/tasks/"+url.PathEscape(id)+"/"+a, nil, nil)
}

// Health returns the raw health document.
// RollbackWorkspace restores the files changed by an applied workspace change set (id from the task result).
func (c *Client) RollbackWorkspace(ctx context.Context, changesetID string) error {
	return c.do(ctx, "POST", "/api/v1/workspace/rollback/"+url.PathEscape(changesetID), nil, nil)
}

func (c *Client) Health(ctx context.Context) (map[string]any, error) {
	var h map[string]any
	err := c.do(ctx, http.MethodGet, "/health", nil, &h)
	return h, err
}

// EmergencyStop halts all agent execution.
func (c *Client) EmergencyStop(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/stop", nil, nil)
}

// Events streams live events until ctx ends. The handler runs on the reading goroutine.
func (c *Client) Events(ctx context.Context, handle func(Event)) error {
	u := "ws" + strings.TrimPrefix(c.BaseURL, "http") + "/api/v1/events"
	if c.Token != "" {
		u += "?token=" + url.QueryEscape(c.Token)
	}
	conn, _, err := websocket.Dial(ctx, u, nil)
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(4 << 20)
	for {
		var ev Event
		if err := wsjson.Read(ctx, conn, &ev); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		handle(ev)
	}
}

// WaitFor polls until the task is terminal or paused (e.g. awaiting approval).
func (c *Client) WaitFor(ctx context.Context, id string, every time.Duration) (*Task, error) {
	if every <= 0 {
		every = time.Second
	}
	for {
		t, err := c.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		if t.Terminal() || t.State == "paused" {
			return t, nil
		}
		select {
		case <-ctx.Done():
			return t, ctx.Err()
		case <-time.After(every):
		}
	}
}

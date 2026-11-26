// Package qureo is the narrow, token-authenticated adapter to the local QUREO
// curriculum service. It intentionally has no browser/session access.
package qureo

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Client struct {
	BaseURL, Token string
	HTTP           *http.Client
}

func New(baseURL, token string) *Client {
	return &Client{BaseURL: strings.TrimRight(baseURL, "/"), Token: token, HTTP: &http.Client{Timeout: 10 * time.Second}}
}
func (c *Client) Configured() bool { return c != nil && c.BaseURL != "" && c.Token != "" }

type Evidence struct {
	Kind         string  `json:"kind"`
	LessonID     int64   `json:"lesson_id,omitempty"`
	Title        string  `json:"title,omitempty"`
	ChapterTitle string  `json:"chapter_title,omitempty"`
	SourceURL    string  `json:"source_url,omitempty"`
	Snippet      string  `json:"snippet"`
	Rank         float64 `json:"rank,omitempty"`
}
type Lesson struct {
	ID           int64  `json:"id"`
	Title        string `json:"title"`
	ChapterTitle string `json:"chapter_title"`
	SourceURL    string `json:"source_url"`
	Excerpt      string `json:"excerpt,omitempty"`
}
type Exercise struct {
	Fingerprint       string `json:"fingerprint"`
	ExerciseType      string `json:"exercise_type"`
	Prompt            string `json:"prompt"`
	VerifiedSolution  string `json:"verified_solution,omitempty"`
	LastVerification  string `json:"last_verification,omitempty"`
	LastFailureReason string `json:"last_failure_reason,omitempty"`
}
type Context struct {
	Matched       bool       `json:"matched"`
	MatchStrategy string     `json:"match_strategy"`
	Lesson        *Lesson    `json:"lesson,omitempty"`
	Topics        []string   `json:"topics"`
	Exercises     []Exercise `json:"exercises"`
	Evidence      []Evidence `json:"evidence"`
	Note          string     `json:"note"`
}
type SearchResult struct {
	LessonID     int64   `json:"lesson_id"`
	Title        string  `json:"title"`
	ChapterTitle string  `json:"chapter_title"`
	SourceURL    string  `json:"source_url"`
	Snippet      string  `json:"snippet"`
	Score        float64 `json:"score"`
}
type LessonEvidence struct {
	Lesson    Lesson     `json:"lesson"`
	Topics    []string   `json:"topics"`
	Exercises []Exercise `json:"exercises"`
	Evidence  []Evidence `json:"evidence"`
	Note      string     `json:"note"`
}
type Attempt struct {
	Fingerprint         string          `json:"fingerprint,omitempty"`
	ExerciseType        string          `json:"exercise_type"`
	QuestionText        string          `json:"question_text"`
	ProposedSolution    string          `json:"proposed_solution"`
	VerificationResult  string          `json:"verification_result"`
	FailureReason       string          `json:"failure_reason,omitempty"`
	ExecutionDurationMS float64         `json:"execution_duration_ms"`
	Provider            string          `json:"provider"`
	Model               string          `json:"model"`
	Strategy            string          `json:"strategy"`
	SourceURL           string          `json:"source_url,omitempty"`
	Context             json.RawMessage `json:"context,omitempty"`
	SourceReferences    json.RawMessage `json:"source_references,omitempty"`
}
type AttemptResult struct {
	Recorded              bool   `json:"recorded"`
	Fingerprint           string `json:"fingerprint"`
	VerificationResult    string `json:"verification_result"`
	VerifiedSolutionSaved bool   `json:"verified_solution_saved"`
	HumanMastery          bool   `json:"human_mastery"`
	Note                  string `json:"note"`
}

func (c *Client) post(ctx context.Context, path string, in, out any) error {
	if !c.Configured() {
		return fmt.Errorf("QUREO service is not configured")
	}
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Token)
	h := c.HTTP
	if h == nil {
		h = http.DefaultClient
	}
	resp, err := h.Do(req)
	if err != nil {
		return fmt.Errorf("QUREO request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("QUREO service returned %d", resp.StatusCode)
	}
	return json.Unmarshal(body, out)
}
func (c *Client) CurrentContext(ctx context.Context, url, title, text string) (Context, error) {
	var out Context
	err := c.post(ctx, "/api/v1/service/context", map[string]string{"url": url, "title": title, "text": text}, &out)
	return out, err
}
func (c *Client) SearchCurriculum(ctx context.Context, query, topic string, chapterID int64, limit int) ([]SearchResult, error) {
	var out struct {
		Results []SearchResult `json:"results"`
	}
	err := c.post(ctx, "/api/v1/service/curriculum/search", map[string]any{"query": query, "topic": topic, "chapter_id": chapterID, "limit": limit}, &out)
	return out.Results, err
}
func (c *Client) LessonEvidence(ctx context.Context, id int64, query string) (LessonEvidence, error) {
	var out LessonEvidence
	err := c.post(ctx, fmt.Sprintf("/api/v1/service/lessons/%d/evidence", id), map[string]string{"query": query}, &out)
	return out, err
}
func (c *Client) RecordAttempt(ctx context.Context, in Attempt) (AttemptResult, error) {
	var out AttemptResult
	err := c.post(ctx, "/api/v1/service/attempts", in, &out)
	return out, err
}

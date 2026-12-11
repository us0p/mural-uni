// Package gemini is a minimal client for Google's Gemini embeddings REST API
// (plain net/http, no SDK).
//
// Wire format verified against the API reference (December 2026):
// https://aistudio.google.com/api-reference/embeddings/batch-embed-contents
//
//	POST {base}/v1beta/models/{model}:batchEmbedContents
//	x-goog-api-key: <key>
//	{"requests":[{"model":"models/{model}",
//	              "content":{"parts":[{"text":"..."}]},
//	              "embedContentConfig":{"taskType":"RETRIEVAL_DOCUMENT","outputDimensionality":768}}]}
//	→ {"embeddings":[{"values":[...]}]}   (same order as the requests)
//
// The embeddings guide (https://aistudio.google.com/docs/embeddings) states
// that gemini-embedding-001 vectors with fewer than 3072 dimensions must be
// normalized by the caller, so every vector is L2-normalized here.
package gemini

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"mural-uni.local/college-api-go/internal/domain"
)

// MaxBatch is the largest number of texts sent in one batchEmbedContents
// request (the API rejects more than 100).
const MaxBatch = 100

// Config configures the client.
type Config struct {
	BaseURL    string // e.g. https://generativelanguage.googleapis.com
	APIKey     string
	Model      string // e.g. gemini-embedding-001 ("models/" prefix optional)
	Dimensions int    // outputDimensionality; must match the vector column
	// Timeout per HTTP attempt; default 30s.
	Timeout time.Duration
	// MaxAttempts per batch (retries on 429 and 5xx); default 4.
	MaxAttempts int
	// HTTPClient overrides the transport (tests).
	HTTPClient *http.Client
}

// Client calls the Gemini embeddings API. The API key is only ever sent in
// the x-goog-api-key header; it is never part of a URL, log or error.
type Client struct {
	cfg      Config
	http     *http.Client
	endpoint string
	model    string
	// sleep waits between retries; replaced in tests.
	sleep func(ctx context.Context, d time.Duration) error
}

// New returns a client.
func New(cfg Config) (*Client, error) {
	if cfg.APIKey == "" {
		return nil, errors.New("gemini: API key is required")
	}
	if cfg.Dimensions <= 0 {
		return nil, errors.New("gemini: dimensions must be positive")
	}
	model := strings.TrimPrefix(strings.TrimSpace(cfg.Model), "models/")
	if model == "" {
		return nil, errors.New("gemini: model is required")
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = 4
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{}
	}
	return &Client{
		cfg:      cfg,
		http:     hc,
		model:    model,
		endpoint: strings.TrimRight(cfg.BaseURL, "/") + "/v1beta/models/" + url.PathEscape(model) + ":batchEmbedContents",
		sleep:    sleepCtx,
	}, nil
}

type part struct {
	Text string `json:"text"`
}

type content struct {
	Parts []part `json:"parts"`
}

type embedConfig struct {
	TaskType             string `json:"taskType"`
	OutputDimensionality int    `json:"outputDimensionality"`
}

type embedRequest struct {
	Model              string      `json:"model"`
	Content            content     `json:"content"`
	EmbedContentConfig embedConfig `json:"embedContentConfig"`
}

type batchRequest struct {
	Requests []embedRequest `json:"requests"`
}

type batchResponse struct {
	Embeddings []struct {
		Values []float32 `json:"values"`
	} `json:"embeddings"`
}

type apiError struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error"`
}

// StatusError is a non-2xx answer from the API.
type StatusError struct {
	StatusCode int
	Status     string // Google's status string, e.g. RESOURCE_EXHAUSTED
	Message    string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("gemini embeddings: HTTP %d %s: %s", e.StatusCode, e.Status, e.Message)
}

func taskType(t domain.EmbeddingTask) string {
	switch t {
	case domain.EmbeddingTaskDocument:
		return "RETRIEVAL_DOCUMENT"
	case domain.EmbeddingTaskQuery:
		return "RETRIEVAL_QUERY"
	default:
		return "TASK_TYPE_UNSPECIFIED"
	}
}

// Embed returns one L2-normalized vector per text, in order. Texts are sent
// in batches of at most MaxBatch.
func (c *Client) Embed(ctx context.Context, texts []string, task domain.EmbeddingTask) ([][]float32, error) {
	out := make([][]float32, 0, len(texts))
	for start := 0; start < len(texts); start += MaxBatch {
		batch := texts[start:min(start+MaxBatch, len(texts))]
		vecs, err := c.embedBatch(ctx, batch, taskType(task))
		if err != nil {
			return nil, err
		}
		out = append(out, vecs...)
	}
	return out, nil
}

func (c *Client) embedBatch(ctx context.Context, texts []string, task string) ([][]float32, error) {
	req := batchRequest{Requests: make([]embedRequest, len(texts))}
	for i, t := range texts {
		req.Requests[i] = embedRequest{
			Model:              "models/" + c.model,
			Content:            content{Parts: []part{{Text: t}}},
			EmbedContentConfig: embedConfig{TaskType: task, OutputDimensionality: c.cfg.Dimensions},
		}
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}

	var lastErr error
	for attempt := 1; attempt <= c.cfg.MaxAttempts; attempt++ {
		resp, retryAfter, err := c.post(ctx, body)
		if err == nil {
			return c.decode(resp, len(texts))
		}
		lastErr = err
		if !retryable(err) || attempt == c.cfg.MaxAttempts || ctx.Err() != nil {
			break
		}
		if err := c.sleep(ctx, backoff(attempt, retryAfter)); err != nil {
			return nil, err
		}
	}
	return nil, lastErr
}

// post sends one attempt and returns the body of a 2xx answer.
func (c *Client) post(ctx context.Context, body []byte) ([]byte, time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", c.cfg.APIKey)
	resp, err := c.http.Do(req)
	if err != nil {
		// *url.Error carries the URL, which holds no secret.
		return nil, 0, fmt.Errorf("gemini embeddings: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, 0, fmt.Errorf("gemini embeddings: read response: %w", err)
	}
	if resp.StatusCode/100 == 2 {
		return data, 0, nil
	}
	se := &StatusError{StatusCode: resp.StatusCode, Message: http.StatusText(resp.StatusCode)}
	var ae apiError
	if json.Unmarshal(data, &ae) == nil && ae.Error.Message != "" {
		se.Status, se.Message = ae.Error.Status, truncate(ae.Error.Message, 300)
	}
	return nil, retryAfterHeader(resp.Header.Get("Retry-After")), se
}

func (c *Client) decode(data []byte, want int) ([][]float32, error) {
	var br batchResponse
	if err := json.Unmarshal(data, &br); err != nil {
		return nil, fmt.Errorf("gemini embeddings: decode response: %w", err)
	}
	if len(br.Embeddings) != want {
		return nil, fmt.Errorf("gemini embeddings: got %d embeddings for %d texts", len(br.Embeddings), want)
	}
	out := make([][]float32, want)
	for i, e := range br.Embeddings {
		if len(e.Values) != c.cfg.Dimensions {
			return nil, fmt.Errorf("gemini embeddings: got %d dimensions, want %d", len(e.Values), c.cfg.Dimensions)
		}
		v, err := normalize(e.Values)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

// normalize scales v to unit L2 norm (required for truncated dimensions).
func normalize(v []float32) ([]float32, error) {
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	norm := math.Sqrt(sum)
	if norm == 0 || math.IsNaN(norm) || math.IsInf(norm, 0) {
		return nil, errors.New("gemini embeddings: invalid (zero or non-finite) vector")
	}
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = float32(float64(x) / norm)
	}
	return out, nil
}

func retryable(err error) bool {
	var se *StatusError
	if errors.As(err, &se) {
		return se.StatusCode == http.StatusTooManyRequests || se.StatusCode >= 500
	}
	return !errors.Is(err, context.Canceled) // network errors and per-attempt timeouts
}

// backoff is exponential (0.5s, 1s, 2s, ...) with jitter, capped at 30s; a
// Retry-After from the server takes precedence (same cap).
func backoff(attempt int, retryAfter time.Duration) time.Duration {
	const maxWait = 30 * time.Second
	if retryAfter > 0 {
		return min(retryAfter, maxWait)
	}
	d := 500 * time.Millisecond << (attempt - 1)
	d += time.Duration(rand.Int64N(int64(d / 4))) //nolint:gosec // jitter, not security
	return min(d, maxWait)
}

func retryAfterHeader(v string) time.Duration {
	if s, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && s > 0 {
		return time.Duration(s) * time.Second
	}
	return 0
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mural-uni.local/college-api-go/internal/domain"
)

const testKey = "test-key-123"

type recorded struct {
	path, key, contentType string
	body                   batchRequest
}

// server answers each request with vectors of dims values (3, 4, 0, ...),
// or with the given failures first.
func server(t *testing.T, dims int, failures []int, rec *[]recorded) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(calls.Add(1))
		var body batchRequest
		data, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(data, &body); err != nil {
			t.Errorf("bad request body: %s", data)
		}
		if rec != nil {
			*rec = append(*rec, recorded{r.URL.Path, r.Header.Get("x-goog-api-key"), r.Header.Get("Content-Type"), body})
		}
		if n <= len(failures) {
			w.WriteHeader(failures[n-1])
			_, _ = w.Write([]byte(`{"error":{"code":429,"message":"Resource has been exhausted","status":"RESOURCE_EXHAUSTED"}}`))
			return
		}
		resp := map[string]any{}
		var embs []map[string]any
		for range body.Requests {
			v := make([]float32, dims)
			v[0], v[1] = 3, 4
			embs = append(embs, map[string]any{"values": v})
		}
		resp["embeddings"] = embs
		_ = json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func newClient(t *testing.T, base string, dims int) *Client {
	t.Helper()
	c, err := New(Config{BaseURL: base + "/", APIKey: testKey, Model: "models/gemini-embedding-001", Dimensions: dims})
	if err != nil {
		t.Fatal(err)
	}
	c.sleep = func(context.Context, time.Duration) error { return nil }
	return c
}

func TestEmbedRequestShapeAndNormalization(t *testing.T) {
	var rec []recorded
	srv, _ := server(t, 768, nil, &rec)
	c := newClient(t, srv.URL, 768)

	vecs, err := c.Embed(context.Background(), []string{"chunk one", "chunk two"}, domain.EmbeddingTaskDocument)
	if err != nil {
		t.Fatal(err)
	}
	if len(vecs) != 2 || len(vecs[0]) != 768 {
		t.Fatalf("got %d vectors", len(vecs))
	}
	if math.Abs(float64(vecs[0][0])-0.6) > 1e-6 || math.Abs(float64(vecs[0][1])-0.8) > 1e-6 {
		t.Fatalf("not normalized: %v", vecs[0][:2])
	}
	r := rec[0]
	if r.path != "/v1beta/models/gemini-embedding-001:batchEmbedContents" || r.key != testKey || r.contentType != "application/json" {
		t.Fatalf("request %+v", r)
	}
	req := r.body.Requests[1]
	if req.Model != "models/gemini-embedding-001" || req.Content.Parts[0].Text != "chunk two" ||
		req.EmbedContentConfig.TaskType != "RETRIEVAL_DOCUMENT" || req.EmbedContentConfig.OutputDimensionality != 768 {
		t.Fatalf("body %+v", req)
	}

	if _, err := c.Embed(context.Background(), []string{"q"}, domain.EmbeddingTaskQuery); err != nil {
		t.Fatal(err)
	}
	if got := rec[1].body.Requests[0].EmbedContentConfig.TaskType; got != "RETRIEVAL_QUERY" {
		t.Fatalf("task %q", got)
	}
}

func TestEmbedRawJSONFieldNames(t *testing.T) {
	var raw string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		raw = string(b)
		_, _ = w.Write([]byte(`{"embeddings":[{"values":[1,0]}]}`))
	}))
	defer srv.Close()
	if _, err := newClient(t, srv.URL, 2).Embed(context.Background(), []string{"hi"}, domain.EmbeddingTaskQuery); err != nil {
		t.Fatal(err)
	}
	want := `{"requests":[{"model":"models/gemini-embedding-001","content":{"parts":[{"text":"hi"}]},"embedContentConfig":{"taskType":"RETRIEVAL_QUERY","outputDimensionality":2}}]}`
	if raw != want {
		t.Fatalf("raw body\n got %s\nwant %s", raw, want)
	}
}

func TestEmbedBatchesOf100(t *testing.T) {
	var rec []recorded
	srv, calls := server(t, 4, nil, &rec)
	texts := make([]string, 250)
	for i := range texts {
		texts[i] = "t"
	}
	vecs, err := newClient(t, srv.URL, 4).Embed(context.Background(), texts, domain.EmbeddingTaskDocument)
	if err != nil {
		t.Fatal(err)
	}
	if len(vecs) != 250 || calls.Load() != 3 || len(rec[0].body.Requests) != 100 || len(rec[2].body.Requests) != 50 {
		t.Fatalf("vecs %d calls %d", len(vecs), calls.Load())
	}
}

func TestEmbedRetriesOn429And5xx(t *testing.T) {
	srv, calls := server(t, 4, []int{429, 503}, nil)
	if _, err := newClient(t, srv.URL, 4).Embed(context.Background(), []string{"x"}, domain.EmbeddingTaskQuery); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 {
		t.Fatalf("calls %d", calls.Load())
	}
}

func TestEmbedGivesUpAndHidesKey(t *testing.T) {
	srv, calls := server(t, 4, []int{500, 500, 500, 500, 500}, nil)
	_, err := newClient(t, srv.URL, 4).Embed(context.Background(), []string{"x"}, domain.EmbeddingTaskQuery)
	var se *StatusError
	if !errors.As(err, &se) || se.StatusCode != 500 || se.Status != "RESOURCE_EXHAUSTED" {
		t.Fatalf("err %v", err)
	}
	if calls.Load() != 4 {
		t.Fatalf("calls %d", calls.Load())
	}
	if strings.Contains(err.Error(), testKey) {
		t.Fatal("error leaks the API key")
	}
}

func TestEmbedDoesNotRetry4xx(t *testing.T) {
	srv, calls := server(t, 4, []int{400, 400}, nil)
	if _, err := newClient(t, srv.URL, 4).Embed(context.Background(), []string{"x"}, domain.EmbeddingTaskQuery); err == nil {
		t.Fatal("want error")
	}
	if calls.Load() != 1 {
		t.Fatalf("calls %d", calls.Load())
	}
}

func TestEmbedRejectsBadResponses(t *testing.T) {
	cases := map[string]string{
		"wrong dims":  `{"embeddings":[{"values":[1,2,3]}]}`,
		"wrong count": `{"embeddings":[]}`,
		"zero vector": `{"embeddings":[{"values":[0,0]}]}`,
		"not json":    `<html>`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(body))
			}))
			defer srv.Close()
			if _, err := newClient(t, srv.URL, 2).Embed(context.Background(), []string{"x"}, domain.EmbeddingTaskQuery); err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestNewValidates(t *testing.T) {
	if _, err := New(Config{Model: "m", Dimensions: 768}); err == nil {
		t.Fatal("missing key accepted")
	}
	if _, err := New(Config{APIKey: "k", Model: "m"}); err == nil {
		t.Fatal("missing dims accepted")
	}
	if _, err := New(Config{APIKey: "k", Dimensions: 1}); err == nil {
		t.Fatal("missing model accepted")
	}
}

func TestBackoff(t *testing.T) {
	if d := backoff(1, 0); d < 500*time.Millisecond || d > 625*time.Millisecond {
		t.Fatalf("first backoff %v", d)
	}
	if d := backoff(20, 0); d != 30*time.Second {
		t.Fatalf("cap %v", d)
	}
	if d := backoff(1, 7*time.Second); d != 7*time.Second {
		t.Fatalf("retry-after %v", d)
	}
}

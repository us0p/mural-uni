package chatapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"mural-uni.local/college-api-go/internal/adapter/rest"
	"mural-uni.local/college-api-go/internal/adapter/rest/handler/chatapi"
	"mural-uni.local/college-api-go/internal/adapter/rest/middleware"
	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/chat"
)

type fakeChat struct {
	answer    domain.ChatAnswer
	err       error
	question  string
	chunks    *int
	principal *domain.Principal
}

func (f *fakeChat) Ask(_ context.Context, p *domain.Principal, q string, n *int) (domain.ChatAnswer, error) {
	f.principal, f.question, f.chunks = p, q, n
	if f.err != nil {
		return domain.ChatAnswer{}, f.err
	}
	// Run the real validation so status codes and messages are covered.
	if _, err := domain.NewChatQuestion(q, n); err != nil {
		return domain.ChatAnswer{}, err
	}
	return f.answer, nil
}

func setup(t *testing.T, principal *domain.Principal) (humatest.TestAPI, *fakeChat) {
	t.Helper()
	_, api := humatest.New(t, rest.Config(false))
	if principal != nil {
		api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
			next(huma.WithContext(ctx, middleware.WithPrincipal(ctx.Context(), *principal)))
		})
	}
	uc := &fakeChat{answer: domain.ChatAnswer{
		Answer:  "AI is artificial intelligence.",
		Sources: []domain.ChatSource{{DocumentID: 1, FileName: "notes.pdf", ChunkIndex: 0, IsPublic: true}},
	}}
	chatapi.Register(api, uc)
	return api, uc
}

func TestChatReturnsAnswerWithSources(t *testing.T) {
	api, uc := setup(t, nil)
	r := api.Post("/api/chat", map[string]any{"question": "what is AI?"})
	if r.Code != http.StatusOK {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	want := `{"answer":"AI is artificial intelligence.","sources":[{"documentId":1,"fileName":"notes.pdf","chunkIndex":0,"isPublic":true}]}`
	if got := strings.TrimSpace(r.Body.String()); got != want {
		t.Fatalf("body %s", got)
	}
	if uc.question != "what is AI?" || uc.chunks != nil || uc.principal != nil {
		t.Fatalf("passed %+v", uc)
	}
}

func TestChatEmptySourcesIsAnArray(t *testing.T) {
	api, uc := setup(t, nil)
	uc.answer = domain.ChatAnswer{Answer: domain.ChatFallbackAnswer, Sources: []domain.ChatSource{}}
	r := api.Post("/api/chat", map[string]any{"question": "x"})
	var body map[string]any
	_ = json.Unmarshal(r.Body.Bytes(), &body)
	if src, ok := body["sources"].([]any); !ok || len(src) != 0 {
		t.Fatalf("sources %v", body["sources"])
	}
}

func TestChatPassesContextChunksAndPrincipal(t *testing.T) {
	p := domain.Principal{UserID: 3, Username: "prof", Role: "professor"}
	api, uc := setup(t, &p)
	r := api.Post("/api/chat", map[string]any{"question": "my question", "contextChunks": 3})
	if r.Code != http.StatusOK || uc.chunks == nil || *uc.chunks != 3 {
		t.Fatalf("%d %v", r.Code, uc.chunks)
	}
	if uc.principal == nil || uc.principal.UserID != 3 {
		t.Fatalf("principal %+v", uc.principal)
	}
}

func TestChatValidationReturns400(t *testing.T) {
	cases := map[string]struct {
		body   string
		detail string
	}{
		"blank":   {`{"question": ""}`, "question: must not be blank"},
		"missing": {`{}`, "question: must not be blank"},
		"below":   {`{"question": "q", "contextChunks": 0}`, "contextChunks: must be greater than or equal to 1"},
		"above":   {`{"question": "q", "contextChunks": 11}`, "contextChunks: must be less than or equal to 10"},
		"type":    {`{"question": 5}`, ""},
		"json":    {`{"question": `, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			api, _ := setup(t, nil)
			r := api.Post("/api/chat", "Content-Type: application/json", strings.NewReader(c.body))
			if r.Code != http.StatusBadRequest {
				t.Fatalf("%d %s", r.Code, r.Body)
			}
			if ct := r.Header().Get("Content-Type"); ct != "application/problem+json" {
				t.Fatalf("content type %q", ct)
			}
			var p struct {
				Detail string `json:"detail"`
				Status int    `json:"status"`
			}
			_ = json.Unmarshal(r.Body.Bytes(), &p)
			if p.Status != 400 || (c.detail != "" && p.Detail != c.detail) {
				t.Fatalf("problem %+v", p)
			}
		})
	}
}

func TestChatUnavailableIs500(t *testing.T) {
	api, uc := setup(t, nil)
	uc.err = chat.ErrUnavailable
	r := api.Post("/api/chat", map[string]any{"question": "q"})
	if r.Code != http.StatusInternalServerError || !strings.Contains(r.Body.String(), "An unexpected error occurred") {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
}

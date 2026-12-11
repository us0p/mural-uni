package noticeapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2/humatest"

	"mural-uni.local/college-api-go/internal/adapter/rest"
	"mural-uni.local/college-api-go/internal/adapter/rest/handler/noticeapi"
	"mural-uni.local/college-api-go/internal/adapter/rest/problem"
	"mural-uni.local/college-api-go/internal/domain"
)

func newAPI(t *testing.T) humatest.TestAPI {
	t.Helper()
	_, api := humatest.New(t, rest.Config(false))
	return api
}

func trimmed(s string) string { return strings.TrimSpace(s) }

func decodeProblem(t *testing.T, body []byte) problem.Error {
	t.Helper()
	var p problem.Error
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatalf("not a problem body: %s", body)
	}
	return p
}

// ---- categories ----

type fakeCategories struct {
	err     error
	gotName string
	gotID   int
}

func (f *fakeCategories) List(context.Context) ([]domain.NoticeCategory, error) {
	return []domain.NoticeCategory{{ID: 1, Name: "geral"}}, f.err
}

func (f *fakeCategories) Get(_ context.Context, id int) (domain.NoticeCategory, error) {
	f.gotID = id
	return domain.NoticeCategory{ID: id, Name: "geral"}, f.err
}

func (f *fakeCategories) Create(_ context.Context, name string) (domain.NoticeCategory, error) {
	f.gotName = name
	return domain.NoticeCategory{ID: 3, Name: name}, f.err
}

func (f *fakeCategories) Update(_ context.Context, id int, name string) (domain.NoticeCategory, error) {
	f.gotID, f.gotName = id, name
	return domain.NoticeCategory{ID: id, Name: name}, f.err
}

func (f *fakeCategories) Delete(_ context.Context, id int) error {
	f.gotID = id
	return f.err
}

func setupCategories(t *testing.T) (humatest.TestAPI, *fakeCategories) {
	t.Helper()
	api := newAPI(t)
	uc := &fakeCategories{}
	noticeapi.RegisterCategories(api, uc)
	return api, uc
}

func TestCategoryRoutesAndShapes(t *testing.T) {
	api, uc := setupCategories(t)

	if r := api.Get("/api/notice-categories"); r.Code != 200 || trimmed(r.Body.String()) != `[{"id":1,"name":"geral"}]` {
		t.Fatalf("list: %d %s", r.Code, r.Body)
	}
	if r := api.Get("/api/notice-categories/7"); r.Code != 200 || uc.gotID != 7 {
		t.Fatalf("get: %d id=%d", r.Code, uc.gotID)
	}
	r := api.Post("/api/notice-categories", map[string]any{"name": "estágio"})
	if r.Code != http.StatusCreated || trimmed(r.Body.String()) != `{"id":3,"name":"estágio"}` || uc.gotName != "estágio" {
		t.Fatalf("create: %d %s", r.Code, r.Body)
	}
	if r := api.Put("/api/notice-categories/2", map[string]any{"name": "eventos"}); r.Code != 200 || uc.gotID != 2 || uc.gotName != "eventos" {
		t.Fatalf("update: %d", r.Code)
	}
	if r := api.Delete("/api/notice-categories/4"); r.Code != http.StatusNoContent || r.Body.Len() != 0 || uc.gotID != 4 {
		t.Fatalf("delete: %d %q", r.Code, r.Body)
	}
}

func TestCategoryErrorsAreMappedToProblems(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		detail string
	}{
		{"not found", &domain.NotFoundError{Resource: "NoticeCategory", ID: 9}, 404, "NoticeCategory not found with id: 9"},
		{"validation", &domain.ValidationError{Field: "name", Message: "must not be blank"}, 400, "name: must not be blank"},
		{"conflict", domain.ErrConflict, 409, problem.IntegrityViolationDetail},
		{"unexpected", errors.New("connection reset"), 500, problem.InternalErrorDetail},
	}
	for _, c := range cases {
		api, uc := setupCategories(t)
		uc.err = c.err
		r := api.Put("/api/notice-categories/9", map[string]any{"name": "x"})
		p := decodeProblem(t, r.Body.Bytes())
		if r.Code != c.status || p.Detail != c.detail || p.Instance != "/api/notice-categories/9" {
			t.Errorf("%s: got %d %+v", c.name, r.Code, p)
		}
		if ct := r.Header().Get("Content-Type"); ct != problem.ContentType {
			t.Errorf("%s: content-type %q", c.name, ct)
		}
	}
}

func TestCategorySchemaValidationIs400(t *testing.T) {
	api, uc := setupCategories(t)
	r := api.Post("/api/notice-categories", map[string]any{"name": strings.Repeat("a", 21)})
	if p := decodeProblem(t, r.Body.Bytes()); r.Code != 400 || !strings.HasPrefix(p.Detail, "name: ") {
		t.Fatalf("got %d %+v", r.Code, p)
	}
	if r := api.Post("/api/notice-categories", map[string]any{}); r.Code != 400 {
		t.Fatalf("missing name: %d", r.Code)
	}
	if uc.gotName != "" {
		t.Fatal("schema-invalid requests must not reach the use case")
	}
}

// ---- stats ----

type fakeStats struct{ st domain.Stats }

func (f fakeStats) Get(context.Context) (domain.Stats, error) { return f.st, nil }

func TestStatsSnakeCaseAndOmitsNullLatestNews(t *testing.T) {
	api := newAPI(t)
	noticeapi.RegisterStats(api, fakeStats{domain.Stats{SemesterEventCount: 1, JobPostCount: 2, ConnectedStudents: 3}})
	r := api.Get("/api/stats")
	if r.Code != 200 || trimmed(r.Body.String()) != `{"semester_event_count":1,"job_post_count":2,"connected_students":3}` {
		t.Fatalf("got %d %s", r.Code, r.Body)
	}

	title := "Hello"
	api = newAPI(t)
	noticeapi.RegisterStats(api, fakeStats{domain.Stats{LatestNews: &title}})
	if r := api.Get("/api/stats"); !strings.Contains(r.Body.String(), `"latest_news":"Hello"`) {
		t.Fatalf("got %s", r.Body)
	}
}

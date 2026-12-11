package noticeapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"mural-uni.local/college-api-go/internal/adapter/rest/handler/noticeapi"
	"mural-uni.local/college-api-go/internal/adapter/rest/middleware"
	"mural-uni.local/college-api-go/internal/domain"
)

// withPrincipal makes every request authenticated as p (what the router's
// authentication middleware does).
func withPrincipal(api humatest.TestAPI, p domain.Principal) {
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		next(huma.WithContext(ctx, middleware.WithPrincipal(ctx.Context(), p)))
	})
}

var created = time.Date(2024, 1, 2, 3, 4, 5, 123456000, time.FixedZone("BRT", -3*3600))

func sampleNotice() domain.Notice {
	return domain.Notice{
		ID: 1, UserID: 7, Username: "prof", Title: "Hello", MarkdownContent: "# hi",
		Category: domain.NoticeCategory{ID: 2, Name: "evento"}, CreatedAt: created, UpdatedAt: created,
	}
}

const sampleJSON = `{"id":1,"userId":7,"username":"prof","title":"Hello","markdownContent":"# hi",` +
	`"coverImgUrl":null,"categoryId":2,"categoryName":"evento",` +
	`"createdAt":"2024-01-02T06:04:05.123456Z","updatedAt":"2024-01-02T06:04:05.123456Z","deletedAt":null}`

type fakeNotices struct {
	err       error
	page      domain.NoticePage
	gotSearch string
	gotPage   int
	gotSize   int
	gotID     int
	gotActor  domain.Principal
	gotDraft  domain.NoticeDraft
	listCalls int
}

func (f *fakeNotices) List(_ context.Context, search string, page, size int) (domain.NoticePage, error) {
	f.listCalls++
	f.gotSearch, f.gotPage, f.gotSize = search, page, size
	p := f.page
	p.Page, p.Size = page, size
	return p, f.err
}

func (f *fakeNotices) Get(_ context.Context, id int) (domain.Notice, error) {
	f.gotID = id
	return sampleNotice(), f.err
}

func (f *fakeNotices) Create(_ context.Context, actor domain.Principal, d domain.NoticeDraft) (domain.Notice, error) {
	f.gotActor, f.gotDraft = actor, d
	return sampleNotice(), f.err
}

func (f *fakeNotices) Update(_ context.Context, actor domain.Principal, id int, d domain.NoticeDraft) (domain.Notice, error) {
	f.gotActor, f.gotID, f.gotDraft = actor, id, d
	return sampleNotice(), f.err
}

func (f *fakeNotices) Delete(_ context.Context, actor domain.Principal, id int) error {
	f.gotActor, f.gotID = actor, id
	return f.err
}

var prof = domain.Principal{UserID: 7, Username: "prof", Role: domain.RoleProfessor}

func setupNotices(t *testing.T, p *domain.Principal) (humatest.TestAPI, *fakeNotices) {
	t.Helper()
	api := newAPI(t)
	if p != nil {
		withPrincipal(api, *p)
	}
	uc := &fakeNotices{page: domain.NoticePage{Content: []domain.Notice{sampleNotice()}, TotalElements: 1, TotalPages: 1}}
	noticeapi.RegisterNotices(api, uc)
	return api, uc
}

func TestListNotices(t *testing.T) {
	api, uc := setupNotices(t, nil)
	r := api.Get("/api/notices")
	want := `{"content":[` + sampleJSON + `],"page":0,"size":10,"totalElements":1,"totalPages":1}`
	if r.Code != http.StatusOK || trimmed(r.Body.String()) != want {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if uc.gotSearch != "" || uc.gotPage != 0 || uc.gotSize != 10 {
		t.Fatalf("defaults: %q %d %d", uc.gotSearch, uc.gotPage, uc.gotSize)
	}

	r = api.Get("/api/notices?search_param=hel%20lo&page=2&size=5")
	if r.Code != http.StatusOK || uc.gotSearch != "hel lo" || uc.gotPage != 2 || uc.gotSize != 5 {
		t.Fatalf("%d %q %d %d", r.Code, uc.gotSearch, uc.gotPage, uc.gotSize)
	}
	var body map[string]any
	_ = json.Unmarshal(r.Body.Bytes(), &body)
	if body["page"] != float64(2) || body["size"] != float64(5) {
		t.Fatalf("body %v", body)
	}
}

func TestListNoticesEmptyContentIsArray(t *testing.T) {
	api, uc := setupNotices(t, nil)
	uc.page = domain.NewNoticePage(nil, 0, 10, 0)
	r := api.Get("/api/notices")
	if r.Code != http.StatusOK || trimmed(r.Body.String()) != `{"content":[],"page":0,"size":10,"totalElements":0,"totalPages":0}` {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
}

func TestListNoticesBadParams(t *testing.T) {
	tests := []struct{ query, detail string }{
		{"page=-1", "Page index must not be less than zero"},
		{"size=0", "Page size must not be less than one"},
		{"size=101", ""},
		{"page=abc", ""},
		{"search_param=" + strings.Repeat("a", 201), ""},
	}
	for _, tc := range tests {
		api, uc := setupNotices(t, nil)
		r := api.Get("/api/notices?" + tc.query)
		if r.Code != http.StatusBadRequest || uc.listCalls != 0 {
			t.Fatalf("%s: %d %s", tc.query, r.Code, r.Body)
		}
		if p := decodeProblem(t, r.Body.Bytes()); tc.detail != "" && p.Detail != tc.detail {
			t.Fatalf("%s: detail %q", tc.query, p.Detail)
		}
	}
}

func TestGetNotice(t *testing.T) {
	api, uc := setupNotices(t, nil)
	r := api.Get("/api/notices/1")
	if r.Code != http.StatusOK || trimmed(r.Body.String()) != sampleJSON || uc.gotID != 1 {
		t.Fatalf("%d %s", r.Code, r.Body)
	}

	uc.err = &domain.NotFoundError{Resource: "Notice", ID: 5}
	r = api.Get("/api/notices/5")
	if p := decodeProblem(t, r.Body.Bytes()); r.Code != http.StatusNotFound || p.Detail != "Notice not found with id: 5" ||
		p.Instance != "/api/notices/5" || r.Header().Get("Content-Type") != "application/problem+json" {
		t.Fatalf("%d %s %v", r.Code, r.Body, r.Header())
	}
}

func TestDeletedAtAndCoverSerialization(t *testing.T) {
	api, uc := setupNotices(t, nil)
	n := sampleNotice()
	cover := "https://img/x.png"
	deleted := time.Date(2024, 2, 1, 0, 0, 0, 0, time.UTC)
	n.CoverImgURL, n.DeletedAt = &cover, &deleted
	uc.page = domain.NoticePage{Content: []domain.Notice{n}, TotalElements: 1, TotalPages: 1}
	r := api.Get("/api/notices")
	if !strings.Contains(r.Body.String(), `"coverImgUrl":"https://img/x.png"`) ||
		!strings.Contains(r.Body.String(), `"deletedAt":"2024-02-01T00:00:00Z"`) {
		t.Fatalf("%s", r.Body)
	}
}

func TestCreateNotice(t *testing.T) {
	api, uc := setupNotices(t, &prof)
	r := api.Post("/api/notices", map[string]any{
		"title": "Hello", "markdownContent": "# hi", "categoryId": 2, "coverImgUrl": "u", "extra": true,
	})
	if r.Code != http.StatusCreated || trimmed(r.Body.String()) != sampleJSON {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	d := uc.gotDraft
	if uc.gotActor != prof || d.Title != "Hello" || d.MarkdownContent != "# hi" || *d.CategoryID != 2 || *d.CoverImgURL != "u" {
		t.Fatalf("actor %+v draft %+v", uc.gotActor, d)
	}

	// Missing and null fields reach the domain, which reports the legacy messages.
	r = api.Post("/api/notices", map[string]any{"title": nil})
	if r.Code != http.StatusCreated || uc.gotDraft.CategoryID != nil || uc.gotDraft.Title != "" || uc.gotDraft.CoverImgURL != nil {
		t.Fatalf("%d %s %+v", r.Code, r.Body, uc.gotDraft)
	}
}

func TestCreateNoticeErrors(t *testing.T) {
	tests := []struct {
		err    error
		status int
		detail string
	}{
		{&domain.ValidationError{Field: "categoryId", Message: "must not be null"}, 400, "categoryId: must not be null"},
		{domain.ErrForbidden, 403, "Access Denied"},
		{&domain.NotFoundError{Resource: "NoticeCategory", ID: 9}, 404, "NoticeCategory not found with id: 9"},
	}
	for _, tc := range tests {
		api, uc := setupNotices(t, &prof)
		uc.err = tc.err
		r := api.Post("/api/notices", map[string]any{"title": "x"})
		if p := decodeProblem(t, r.Body.Bytes()); r.Code != tc.status || p.Detail != tc.detail {
			t.Fatalf("%v: %d %s", tc.err, r.Code, r.Body)
		}
	}

	api, _ := setupNotices(t, &prof)
	if r := api.Post("/api/notices", strings.NewReader("{bad")); r.Code != http.StatusBadRequest {
		t.Fatalf("malformed JSON: %d", r.Code)
	}
}

func TestAnonymousWriteGetsZeroPrincipal(t *testing.T) {
	api, uc := setupNotices(t, nil)
	uc.err = domain.ErrForbidden
	r := api.Delete("/api/notices/1")
	if r.Code != http.StatusForbidden || uc.gotActor != (domain.Principal{}) {
		t.Fatalf("%d %+v", r.Code, uc.gotActor)
	}
}

func TestUpdateNotice(t *testing.T) {
	api, uc := setupNotices(t, &prof)
	r := api.Put("/api/notices/3", map[string]any{"title": "T", "markdownContent": "M", "categoryId": 1})
	if r.Code != http.StatusOK || trimmed(r.Body.String()) != sampleJSON || uc.gotID != 3 || uc.gotDraft.Title != "T" || uc.gotActor != prof {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	uc.err = &domain.NotFoundError{Resource: "Notice", ID: 3}
	if r = api.Put("/api/notices/3", map[string]any{"title": "T"}); r.Code != http.StatusNotFound {
		t.Fatalf("%d", r.Code)
	}
}

func TestDeleteNotice(t *testing.T) {
	api, uc := setupNotices(t, &prof)
	r := api.Delete("/api/notices/4")
	if r.Code != http.StatusNoContent || r.Body.Len() != 0 || uc.gotID != 4 || uc.gotActor != prof {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	uc.err = &domain.NotFoundError{Resource: "Notice", ID: 4}
	if r = api.Delete("/api/notices/4"); r.Code != http.StatusNotFound {
		t.Fatalf("%d", r.Code)
	}
}

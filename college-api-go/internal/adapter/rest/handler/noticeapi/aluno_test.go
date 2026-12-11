package noticeapi_test

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2/humatest"

	"mural-uni.local/college-api-go/internal/adapter/rest/handler/noticeapi"
	"mural-uni.local/college-api-go/internal/domain"
)

type fakeAluno struct {
	err         error
	gotUser     int
	gotNotice   int
	gotCats     []int
	setCalled   bool
	presences   []domain.NoticeWithPresence
	subscribed  []domain.NoticeCategory
	markCalls   int
	removeCalls int
}

func (f *fakeAluno) Dashboard(_ context.Context, userID int) (domain.AlunoStats, error) {
	f.gotUser = userID
	return domain.AlunoStats{EventsAttended: 3, DaysOnPlatform: 12}, f.err
}

func (f *fakeAluno) Subscriptions(_ context.Context, userID int) ([]domain.NoticeCategory, error) {
	f.gotUser = userID
	return f.subscribed, f.err
}

func (f *fakeAluno) SetSubscriptions(_ context.Context, userID int, ids []int) error {
	f.gotUser, f.gotCats, f.setCalled = userID, ids, true
	return f.err
}

func (f *fakeAluno) Presences(_ context.Context, userID int) ([]domain.NoticeWithPresence, error) {
	f.gotUser = userID
	return f.presences, f.err
}

func (f *fakeAluno) MarkPresence(_ context.Context, userID, noticeID int) error {
	f.gotUser, f.gotNotice = userID, noticeID
	f.markCalls++
	return f.err
}

func (f *fakeAluno) RemovePresence(_ context.Context, userID, noticeID int) error {
	f.gotUser, f.gotNotice = userID, noticeID
	f.removeCalls++
	return f.err
}

var student = domain.Principal{UserID: 42, Username: "al", Role: domain.RoleAluno}

func setupAluno(t *testing.T, p *domain.Principal) (humatest.TestAPI, *fakeAluno) {
	t.Helper()
	api := newAPI(t)
	if p != nil {
		withPrincipal(api, *p)
	}
	uc := &fakeAluno{}
	noticeapi.RegisterAluno(api, uc)
	return api, uc
}

func TestAlunoDashboard(t *testing.T) {
	api, uc := setupAluno(t, &student)
	r := api.Get("/api/aluno/dashboard")
	if r.Code != http.StatusOK || trimmed(r.Body.String()) != `{"eventsAttended":3,"daysOnPlatform":12}` || uc.gotUser != 42 {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	uc.err = &domain.NotFoundError{Resource: "User", ID: 42}
	if r = api.Get("/api/aluno/dashboard"); r.Code != http.StatusNotFound {
		t.Fatalf("%d", r.Code)
	}
}

func TestAlunoSubscriptions(t *testing.T) {
	api, uc := setupAluno(t, &student)
	uc.subscribed = []domain.NoticeCategory{}
	if r := api.Get("/api/aluno/subscriptions"); r.Code != http.StatusOK || trimmed(r.Body.String()) != `[]` {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	uc.subscribed = []domain.NoticeCategory{{ID: 2, Name: "evento"}}
	if r := api.Get("/api/aluno/subscriptions"); trimmed(r.Body.String()) != `[{"id":2,"name":"evento"}]` {
		t.Fatalf("%s", r.Body)
	}

	r := api.Put("/api/aluno/subscriptions", map[string]any{"categoryIds": []int{1, 3}})
	if r.Code != http.StatusNoContent || r.Body.Len() != 0 || !slices.Equal(uc.gotCats, []int{1, 3}) || uc.gotUser != 42 {
		t.Fatalf("%d %s %v", r.Code, r.Body, uc.gotCats)
	}
	if r = api.Put("/api/aluno/subscriptions", map[string]any{"categoryIds": []int{}}); r.Code != http.StatusNoContent || len(uc.gotCats) != 0 {
		t.Fatalf("empty: %d", r.Code)
	}

	uc.err = errors.Join(domain.ErrConflict, errors.New("dup"))
	if r = api.Put("/api/aluno/subscriptions", map[string]any{"categoryIds": []int{1, 1}}); r.Code != http.StatusConflict {
		t.Fatalf("dup: %d", r.Code)
	}
	uc.err = &domain.NotFoundError{Resource: "NoticeCategory", ID: 9}
	if r = api.Put("/api/aluno/subscriptions", map[string]any{"categoryIds": []int{9}}); r.Code != http.StatusNotFound {
		t.Fatalf("unknown: %d", r.Code)
	}
}

func TestAlunoSubscriptionsBadBody(t *testing.T) {
	for _, body := range []any{map[string]any{}, map[string]any{"categoryIds": nil}, strings.NewReader("{bad")} {
		api, uc := setupAluno(t, &student)
		if r := api.Put("/api/aluno/subscriptions", body); r.Code != http.StatusBadRequest || uc.setCalled {
			t.Fatalf("%v: %d %s", body, r.Code, r.Body)
		}
	}
}

func TestAlunoPresences(t *testing.T) {
	api, uc := setupAluno(t, &student)
	uc.presences = []domain.NoticeWithPresence{{Notice: sampleNotice(), Attended: true}}
	r := api.Get("/api/aluno/presences")
	if r.Code != http.StatusOK || trimmed(r.Body.String()) != `[{"notice":`+sampleJSON+`,"attended":true}]` {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	uc.presences = []domain.NoticeWithPresence{}
	if r = api.Get("/api/aluno/presences"); trimmed(r.Body.String()) != `[]` {
		t.Fatalf("%s", r.Body)
	}
}

func TestAlunoMarkAndRemovePresence(t *testing.T) {
	api, uc := setupAluno(t, &student)
	// The frontend posts an empty JSON object.
	r := api.Post("/api/aluno/presences/10", map[string]any{})
	if r.Code != http.StatusNoContent || r.Body.Len() != 0 || uc.gotNotice != 10 || uc.gotUser != 42 {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if r = api.Post("/api/aluno/presences/10"); r.Code != http.StatusNoContent || uc.markCalls != 2 {
		t.Fatalf("no body: %d", r.Code)
	}
	r = api.Delete("/api/aluno/presences/10")
	if r.Code != http.StatusNoContent || r.Body.Len() != 0 || uc.removeCalls != 1 {
		t.Fatalf("%d %s", r.Code, r.Body)
	}

	uc.err = domain.ErrPresenceNotEvent
	r = api.Post("/api/aluno/presences/11")
	if p := decodeProblem(t, r.Body.Bytes()); r.Code != http.StatusForbidden || p.Detail != "Presence can only be marked for 'evento' notices" {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	uc.err = &domain.NotFoundError{Resource: "Notice", ID: 99}
	if r = api.Post("/api/aluno/presences/99"); r.Code != http.StatusNotFound {
		t.Fatalf("%d", r.Code)
	}
}

func TestAlunoRequiresPrincipal(t *testing.T) {
	api, uc := setupAluno(t, nil)
	for _, r := range []interface{ Result() *http.Response }{
		api.Get("/api/aluno/dashboard"),
		api.Get("/api/aluno/subscriptions"),
		api.Put("/api/aluno/subscriptions", map[string]any{"categoryIds": []int{}}),
		api.Get("/api/aluno/presences"),
		api.Post("/api/aluno/presences/1"),
		api.Delete("/api/aluno/presences/1"),
	} {
		res := r.Result()
		_ = res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			t.Fatalf("%s: %d", res.Request.URL, res.StatusCode)
		}
	}
	if uc.setCalled || uc.markCalls+uc.removeCalls != 0 {
		t.Fatal("use case must not run anonymously")
	}
}

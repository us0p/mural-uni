package middleware_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"mural-uni.local/college-api-go/internal/adapter/rest/middleware"
	"mural-uni.local/college-api-go/internal/domain"
)

// fakeAuth accepts tokens of the form "<role>" and fails on "db-down".
type fakeAuth struct{ seen []string }

func (f *fakeAuth) Authenticate(_ context.Context, token string) (domain.Principal, error) {
	f.seen = append(f.seen, token)
	switch token {
	case domain.RoleAdmin, domain.RoleAluno:
		return domain.Principal{Username: "u", UserID: 1, Role: token}, nil
	case "db-down":
		return domain.Principal{}, errors.New("db down")
	default:
		return domain.Principal{}, domain.ErrUnauthenticated
	}
}

func principalAfter(t *testing.T, auth *fakeAuth, prepare func(*http.Request)) (domain.Principal, bool) {
	t.Helper()
	var (
		got domain.Principal
		ok  bool
	)
	h := middleware.Authenticate(auth)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got, ok = middleware.PrincipalFrom(r.Context())
	}))
	req := httptest.NewRequest("GET", "/", http.NoBody)
	prepare(req)
	h.ServeHTTP(httptest.NewRecorder(), req)
	return got, ok
}

func cookie(v string) func(*http.Request) {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: middleware.CookieName, Value: v}) }
}

func TestAuthenticateTokenSources(t *testing.T) {
	auth := &fakeAuth{}
	if p, ok := principalAfter(t, auth, cookie("admin")); !ok || p.Role != domain.RoleAdmin {
		t.Fatalf("cookie: %+v %v", p, ok)
	}
	if p, ok := principalAfter(t, auth, func(r *http.Request) { r.Header.Set("Authorization", "Bearer aluno") }); !ok || p.Role != domain.RoleAluno {
		t.Fatalf("bearer: %+v %v", p, ok)
	}
	p, ok := principalAfter(t, auth, func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer aluno")
		cookie("admin")(r)
	})
	if !ok || p.Role != domain.RoleAluno {
		t.Fatalf("bearer must win over cookie: %+v", p)
	}
	if _, ok := principalAfter(t, auth, func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer forged")
		cookie("admin")(r)
	}); ok {
		t.Fatal("an invalid bearer token must not fall back to the cookie")
	}
}

func TestAuthenticateAnonymousCases(t *testing.T) {
	for name, prep := range map[string]func(*http.Request){
		"no token":   func(*http.Request) {},
		"rejected":   cookie("forged"),
		"infra fail": cookie("db-down"),
		"basic auth": func(r *http.Request) { r.SetBasicAuth("a", "b") },
	} {
		auth := &fakeAuth{}
		if _, ok := principalAfter(t, auth, prep); ok {
			t.Errorf("%s: expected anonymous", name)
		}
		if name == "no token" && len(auth.seen) != 0 {
			t.Error("authenticator must not be called without a token")
		}
	}
}

// rolePolicy allows /open to everyone and /staff to admins.
type rolePolicy struct{}

func (rolePolicy) Allowed(_, path string, p *domain.Principal) bool {
	return path == "/open" || (path == "/staff" && p != nil && p.Role == domain.RoleAdmin)
}

func TestAuthorize(t *testing.T) {
	teapot := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	h := middleware.Authorize(rolePolicy{}, func(p string) bool { return p == "/healthz" })(teapot)

	serve := func(path string, p *domain.Principal) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, http.NoBody)
		if p != nil {
			req = req.WithContext(middleware.WithPrincipal(req.Context(), *p))
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	if rec := serve("/staff", nil); rec.Code != http.StatusForbidden || rec.Header().Get("Content-Type") != "application/problem+json" {
		t.Fatalf("anonymous: %d %v", rec.Code, rec.Header())
	}
	if serve("/staff", &domain.Principal{Role: domain.RoleAluno}).Code != http.StatusForbidden {
		t.Fatal("wrong role must get 403")
	}
	if serve("/staff", &domain.Principal{Role: domain.RoleAdmin}).Code != http.StatusTeapot {
		t.Fatal("admin must pass")
	}
	if serve("/open", nil).Code != http.StatusTeapot || serve("/healthz", nil).Code != http.StatusTeapot {
		t.Fatal("public and bypassed paths must pass")
	}
}

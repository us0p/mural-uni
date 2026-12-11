package router_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"

	"mural-uni.local/college-api-go/internal/adapter/rest/handler/identityapi"
	"mural-uni.local/college-api-go/internal/adapter/rest/middleware"
	"mural-uni.local/college-api-go/internal/adapter/rest/router"
	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/access"
)

// tokenIsRole authenticates the token "<role>" as user 1 with that role.
type tokenIsRole struct{}

func (tokenIsRole) Authenticate(_ context.Context, token string) (domain.Principal, error) {
	switch token {
	case domain.RoleAdmin, domain.RoleProfessor, domain.RoleAluno:
		return domain.Principal{Username: "u", UserID: 1, Role: token}, nil
	}
	return domain.Principal{}, domain.ErrUnauthenticated
}

type roles []domain.Role

func (r roles) List(context.Context) ([]domain.Role, error) { return r, nil }

type harness struct {
	srv *httptest.Server
}

type loginOut struct{ Body struct{ OK bool } }

func newHarness(t *testing.T, docs bool) *harness {
	t.Helper()
	h := router.New(router.Options{
		DocsEnabled:    docs,
		AllowedOrigins: []string{"http://localhost:3000"},
		Authenticator:  tokenIsRole{},
		Policy: access.NewAuthorizer([]domain.AccessRule{
			{Pattern: "/api/**", Method: "OPTIONS", AllowedRoles: domain.AccessPublic, Priority: 2000},
			{Pattern: "/api/auth/login", Method: "POST", AllowedRoles: domain.AccessPublic, Priority: 1000},
			{Pattern: "/api/roles", Method: "GET", AllowedRoles: "admin,professor,aluno", Priority: 540},
			{Pattern: "/**", AllowedRoles: "admin,professor", Priority: 500},
		}),
		RateLimiter: middleware.NewRateLimiter(middleware.DefaultPolicies, nil),
		Register: func(api huma.API) {
			identityapi.RegisterRoles(api, roles{{ID: 1, Name: "admin"}})
			huma.Post(api, "/api/auth/login", func(context.Context, *struct{}) (*loginOut, error) {
				out := &loginOut{}
				out.Body.OK = true
				return out, nil
			})
		},
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &harness{srv: srv}
}

func (h *harness) do(t *testing.T, method, path, token string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), method, h.srv.URL+path, http.NoBody)
	if token != "" {
		req.AddCookie(&http.Cookie{Name: middleware.CookieName, Value: token})
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, strings.TrimSpace(string(b))
}

func TestNativeRouteServedByGoWithAuthorization(t *testing.T) {
	h := newHarness(t, false)
	if r, _ := h.do(t, "GET", "/api/roles", ""); r.StatusCode != http.StatusForbidden {
		t.Fatalf("anonymous: %d", r.StatusCode)
	}
	r, body := h.do(t, "GET", "/api/roles", domain.RoleAluno)
	if r.StatusCode != http.StatusOK || body != `[{"id":1,"name":"admin"}]` {
		t.Fatalf("aluno: %d %s", r.StatusCode, body)
	}
	if r.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatal("security headers missing")
	}
}

func TestUnknownRoutesAre404ProblemsAfterEdgeChecks(t *testing.T) {
	h := newHarness(t, false)
	r, body := h.do(t, "GET", "/api/nope", domain.RoleAdmin)
	if r.StatusCode != http.StatusNotFound || r.Header.Get("Content-Type") != "application/problem+json" ||
		!strings.Contains(body, `"status":404`) {
		t.Fatalf("unknown route: %d %s %s", r.StatusCode, r.Header.Get("Content-Type"), body)
	}
	// Edge authorization still applies first.
	if r, _ := h.do(t, "GET", "/api/nope", domain.RoleAluno); r.StatusCode != http.StatusForbidden {
		t.Fatalf("aluno on staff route: %d", r.StatusCode)
	}
}

func TestRateLimitAppliesToLogin(t *testing.T) {
	h := newHarness(t, false)
	for range 5 {
		h.do(t, "POST", "/api/auth/login", "")
	}
	if r, _ := h.do(t, "POST", "/api/auth/login", ""); r.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("got %d", r.StatusCode)
	}
}

func TestHealthIsPublic(t *testing.T) {
	h := newHarness(t, false)
	if r, body := h.do(t, "GET", router.HealthPath, ""); r.StatusCode != http.StatusOK || body != `{"status":"UP"}` {
		t.Fatalf("got %d %s", r.StatusCode, body)
	}
}

func TestDocsOnlyWhenEnabled(t *testing.T) {
	off := newHarness(t, false)
	if r, _ := off.do(t, "GET", "/openapi.json", domain.RoleAdmin); r.StatusCode != http.StatusNotFound {
		t.Fatalf("with docs disabled, /openapi.json must be 404, got %d", r.StatusCode)
	}

	on := newHarness(t, true)
	r, body := on.do(t, "GET", "/openapi.json", "")
	if r.StatusCode != http.StatusOK {
		t.Fatalf("openapi: %d", r.StatusCode)
	}
	var spec struct {
		Paths map[string]any `json:"paths"`
	}
	if err := json.Unmarshal([]byte(body), &spec); err != nil {
		t.Fatal(err)
	}
	if _, ok := spec.Paths["/api/roles"]; !ok {
		t.Fatalf("generated spec misses /api/roles: %v", spec.Paths)
	}
	if r, _ := on.do(t, "GET", "/docs", ""); r.StatusCode != http.StatusOK {
		t.Fatalf("docs ui: %d", r.StatusCode)
	}
}

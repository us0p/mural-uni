package access

import (
	"testing"

	"mural-uni.local/college-api-go/internal/domain"
)

func rule(pattern, method, roles string, priority int) domain.AccessRule {
	return domain.AccessRule{Pattern: pattern, Method: method, AllowedRoles: roles, Priority: priority}
}

// seededRules is the content of route_access_rules after migrations V25–V28.
var seededRules = []domain.AccessRule{
	rule("/api/**", "OPTIONS", "PUBLIC", 2000),
	rule("/api/auth/login", "POST", "PUBLIC", 1000),
	rule("/api/auth/logout", "POST", "PUBLIC", 1000),
	rule("/api/auth/set-password", "POST", "PUBLIC", 1000),
	rule("/api/auth/forgot-password", "POST", "PUBLIC", 1000),
	rule("/api/aluno/dashboard", "GET", "aluno", 930),
	rule("/api/aluno/subscriptions", "GET", "aluno", 920),
	rule("/api/aluno/subscriptions", "PUT", "aluno", 920),
	rule("/api/aluno/presences", "GET", "aluno", 920),
	rule("/api/aluno/presences/**", "POST", "aluno", 920),
	rule("/api/aluno/presences/**", "DELETE", "aluno", 920),
	rule("/api/documents/mine", "GET", "admin,professor,aluno", 910),
	rule("/api/notices", "GET", "PUBLIC", 900),
	rule("/api/notices/**", "GET", "PUBLIC", 900),
	rule("/api/notice-categories", "GET", "PUBLIC", 900),
	rule("/api/notice-categories/**", "GET", "PUBLIC", 900),
	rule("/api/stats", "GET", "PUBLIC", 900),
	rule("/api/documents/public", "GET", "PUBLIC", 900),
	rule("/api/documents/public/**", "GET", "PUBLIC", 900),
	rule("/api/documents/*/download", "", "admin,professor,aluno", 895),
	rule("/swagger-ui/**", "", "admin", 800),
	rule("/swagger-ui.html", "", "admin", 800),
	rule("/api-docs/**", "", "admin", 800),
	rule("/v3/api-docs/**", "", "admin", 800),
	rule("/api/users", "POST", "admin", 700),
	rule("/api/users/**", "PUT", "admin", 700),
	rule("/api/users/**", "DELETE", "admin", 700),
	rule("/api/users/students", "GET", "admin,professor", 610),
	rule("/api/users", "GET", "admin,professor", 600),
	rule("/api/users/**", "GET", "admin,professor", 600),
	rule("/api/auth/me", "", "admin,professor,aluno", 550),
	rule("/api/roles", "GET", "admin,professor,aluno", 540),
	rule("/api/chat", "POST", "PUBLIC", 530),
	rule("/**", "", "admin,professor", 500),
}

func TestAuthorizerSeededRulesMatrix(t *testing.T) {
	a := NewAuthorizer(seededRules)
	admin := &domain.Principal{UserID: 1, Role: domain.RoleAdmin}
	prof := &domain.Principal{UserID: 2, Role: domain.RoleProfessor}
	aluno := &domain.Principal{UserID: 3, Role: domain.RoleAluno}

	cases := []struct {
		method, path string
		who          *domain.Principal
		want         bool
	}{
		// public reads
		{"GET", "/api/stats", nil, true},
		{"GET", "/api/notices", nil, true},
		{"GET", "/api/notices/42", nil, true},
		{"GET", "/api/notice-categories", nil, true},
		{"GET", "/api/notice-categories/3", nil, true},
		{"GET", "/api/documents/public/7/download", nil, true},
		{"POST", "/api/chat", nil, true},
		{"POST", "/api/auth/login", nil, true},
		{"OPTIONS", "/api/anything/at/all", nil, true},
		// writes fall to the admin,professor catch-all
		{"POST", "/api/notice-categories", nil, false},
		{"POST", "/api/notice-categories", aluno, false},
		{"POST", "/api/notice-categories", prof, true},
		{"DELETE", "/api/notice-categories/1", admin, true},
		{"PUT", "/api/notices/1", aluno, false},
		// user management
		{"POST", "/api/users", prof, false},
		{"POST", "/api/users", admin, true},
		{"GET", "/api/users", prof, true},
		{"GET", "/api/users/students", aluno, false},
		{"DELETE", "/api/users/5", prof, false},
		// aluno portal is aluno-only: admins are blocked
		{"GET", "/api/aluno/dashboard", aluno, true},
		{"GET", "/api/aluno/dashboard", admin, false},
		{"POST", "/api/aluno/presences/9", aluno, true},
		{"PATCH", "/api/aluno/presences/9", aluno, false},
		// documents
		{"GET", "/api/documents/mine", aluno, true},
		{"GET", "/api/documents/12/download", aluno, true},
		{"GET", "/api/documents/12/download", nil, false},
		{"GET", "/api/documents", aluno, false},
		// any authenticated role
		{"GET", "/api/auth/me", aluno, true},
		{"GET", "/api/auth/me", nil, false},
		{"GET", "/api/roles", aluno, true},
		// legacy swagger is admin-only
		{"GET", "/swagger-ui/index.html", prof, false},
		{"GET", "/api-docs", admin, true},
		// unknown routes: catch-all for staff, denied for everyone else
		{"GET", "/does/not/exist", nil, false},
		{"GET", "/does/not/exist", aluno, false},
		{"GET", "/does/not/exist", admin, true},
	}
	for _, c := range cases {
		if got := a.Allowed(c.method, c.path, c.who); got != c.want {
			role := "anonymous"
			if c.who != nil {
				role = c.who.Role
			}
			t.Errorf("%s %s as %s: got %v, want %v", c.method, c.path, role, got, c.want)
		}
	}
}

func TestAuthorizerPriorityFirstMatchWins(t *testing.T) {
	a := NewAuthorizer([]domain.AccessRule{
		rule("/**", "", "admin", 1),
		rule("/api/x", "GET", "PUBLIC", 10),
	})
	if !a.Allowed("GET", "/api/x", nil) {
		t.Fatal("higher-priority PUBLIC rule must win regardless of input order")
	}
}

func TestAuthorizerKeywords(t *testing.T) {
	a := NewAuthorizer([]domain.AccessRule{rule("/me", "", "AUTHENTICATED", 1)})
	if a.Allowed("GET", "/me", nil) {
		t.Error("AUTHENTICATED must reject anonymous")
	}
	if !a.Allowed("GET", "/me", &domain.Principal{Role: "anything"}) {
		t.Error("AUTHENTICATED must accept any role")
	}
}

func TestAuthorizerDefaultDeny(t *testing.T) {
	if NewAuthorizer(nil).Allowed("GET", "/", &domain.Principal{Role: domain.RoleAdmin}) {
		t.Fatal("no rules must deny everything")
	}
}

func TestAuthorizerFallbackIsAdminOnly(t *testing.T) {
	a := NewAuthorizer(domain.FallbackAccessRules())
	if a.Allowed("GET", "/api/stats", nil) || !a.Allowed("GET", "/api/stats", &domain.Principal{Role: domain.RoleAdmin}) {
		t.Fatal("fallback must allow admin only")
	}
}

func TestAntMatching(t *testing.T) {
	cases := []struct {
		pattern, path string
		want          bool
	}{
		{"/api/notices/**", "/api/notices", true},
		{"/api/notices/**", "/api/notices/", true},
		{"/api/notices/**", "/api/notices/1/x", true},
		{"/api/notices/**", "/api/noticesX", false},
		{"/api/stats", "/api/stats/", false},
		{"/api/stats", "/API/stats", false},
		{"/api/documents/*/download", "/api/documents/12/download", true},
		{"/api/documents/*/download", "/api/documents/download", false},
		{"/api/documents/*/download", "/api/documents/1/2/download", false},
		{"/a/**/z", "/a/z", true},
		{"/a/**/z", "/a/b/c/z", true},
		{"/file?.txt", "/file1.txt", true},
		{"/**", "/", true},
	}
	for _, c := range cases {
		segs := splitPath(c.path)
		trailing := len(c.path) > 1 && c.path[len(c.path)-1] == '/'
		if got := matchSegments(splitPath(c.pattern), segs, trailing); got != c.want {
			t.Errorf("%q vs %q: got %v, want %v", c.pattern, c.path, got, c.want)
		}
	}
}

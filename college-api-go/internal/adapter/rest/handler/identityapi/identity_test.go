package identityapi_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/danielgtaylor/huma/v2/humatest"

	"mural-uni.local/college-api-go/internal/adapter/rest"
	"mural-uni.local/college-api-go/internal/adapter/rest/handler/identityapi"
	"mural-uni.local/college-api-go/internal/adapter/rest/middleware"
	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/auth"
)

func ptr[T any](v T) *T { return &v }

// withPrincipal makes every request authenticated as p (the middleware chain
// is tested in the router package).
func withPrincipal(api humatest.TestAPI, p domain.Principal) {
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		next(huma.WithContext(ctx, middleware.WithPrincipal(ctx.Context(), p)))
	})
}

var (
	adminP     = domain.Principal{Username: "admin", UserID: 1, Role: "admin"}
	professorP = domain.Principal{Username: "prof", UserID: 2, Role: "professor"}
	alunoP     = domain.Principal{Username: "aluno", UserID: 3, Role: "aluno"}
)

var aliceUser = domain.User{
	ID: 7, Username: "alice", Email: "alice@test.com", Role: domain.Role{ID: 1, Name: "admin"}, RA: ptr("RA1"),
}

// ---- auth ----

type fakeAuth struct {
	err        error
	gotUser    string
	gotPass    string
	gotLogout  *domain.Principal
	logoutHit  bool
	gotRefresh domain.Principal
	gotToken   string
	gotEmail   string
}

func (f *fakeAuth) Login(_ context.Context, u, p string) (auth.Session, error) {
	f.gotUser, f.gotPass = u, p
	return auth.Session{Token: "tok.en", User: aliceUser}, f.err
}

func (f *fakeAuth) Refresh(_ context.Context, p domain.Principal) (auth.Session, error) {
	f.gotRefresh = p
	return auth.Session{Token: "fresh", User: aliceUser}, f.err
}

func (f *fakeAuth) Logout(_ context.Context, p *domain.Principal) error {
	f.logoutHit, f.gotLogout = true, p
	return f.err
}

func (f *fakeAuth) SetPassword(_ context.Context, tok, pw string) error {
	f.gotToken, f.gotPass = tok, pw
	return f.err
}

func (f *fakeAuth) RequestPasswordReset(_ context.Context, email string) error {
	f.gotEmail = email
	return f.err
}

const ttl = 86400000 * time.Millisecond

func TestLoginSetsCookieAndOmitsToken(t *testing.T) {
	api := newAPI(t)
	uc := &fakeAuth{}
	identityapi.RegisterAuth(api, uc, ttl)
	resp := api.Post("/api/auth/login", map[string]any{"username": "alice", "password": "secret123", "extra": 1})
	if resp.Code != http.StatusOK {
		t.Fatalf("got %d %s", resp.Code, resp.Body)
	}
	want := `{"userId":7,"username":"alice","email":"alice@test.com","phoneNumber":null,"ra":"RA1","roleId":1,"roleName":"admin"}`
	if got := trimmed(resp.Body.String()); got != want {
		t.Fatalf("body %s", got)
	}
	if got := resp.Header().Get("Set-Cookie"); got != "token=tok.en; HttpOnly; Secure; SameSite=Strict; Path=/; Max-Age=86400" {
		t.Fatalf("cookie %q", got)
	}
	if uc.gotUser != "alice" || uc.gotPass != "secret123" {
		t.Fatal("credentials not forwarded")
	}
}

func TestLoginCookieMaxAgeTruncatesMilliseconds(t *testing.T) {
	api := newAPI(t)
	identityapi.RegisterAuth(api, &fakeAuth{}, 1999*time.Millisecond)
	resp := api.Post("/api/auth/login", map[string]any{"username": "a", "password": "b"})
	if got := resp.Header().Get("Set-Cookie"); !strings.HasSuffix(got, "; Max-Age=1") {
		t.Fatalf("cookie %q", got)
	}
}

func TestLoginErrors(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		body   any
		status int
		detail string
	}{
		{"bad credentials", domain.ErrInvalidCredentials, map[string]any{"username": "a", "password": "b"}, 401, "Invalid username or password"},
		{"validation", &domain.ValidationError{Field: "username", Message: "must not be blank"}, map[string]any{}, 400, "username: must not be blank"},
		{"nulls accepted", &domain.ValidationError{Field: "username", Message: "must not be blank"}, map[string]any{"username": nil}, 400, "username: must not be blank"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := newAPI(t)
			identityapi.RegisterAuth(api, &fakeAuth{err: tt.err}, ttl)
			resp := api.Post("/api/auth/login", tt.body)
			if resp.Code != tt.status || !strings.Contains(resp.Body.String(), `"detail":"`+tt.detail+`"`) {
				t.Fatalf("got %d %s", resp.Code, resp.Body)
			}
			if ct := resp.Header().Get("Content-Type"); ct != "application/problem+json" {
				t.Fatalf("content type %q", ct)
			}
			if resp.Header().Get("Set-Cookie") != "" {
				t.Fatal("cookie on failure")
			}
		})
	}
}

func TestMeRefreshesCookie(t *testing.T) {
	api := newAPI(t)
	withPrincipal(api, adminP)
	uc := &fakeAuth{}
	identityapi.RegisterAuth(api, uc, ttl)
	resp := api.Get("/api/auth/me")
	if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), `"userId":7`) {
		t.Fatalf("got %d %s", resp.Code, resp.Body)
	}
	if got := resp.Header().Get("Set-Cookie"); got != "token=fresh; HttpOnly; Secure; SameSite=Strict; Path=/; Max-Age=86400" {
		t.Fatalf("cookie %q", got)
	}
	if uc.gotRefresh != adminP {
		t.Fatal("principal not forwarded")
	}
}

func TestMeAnonymousIs403(t *testing.T) {
	api := newAPI(t)
	identityapi.RegisterAuth(api, &fakeAuth{}, ttl)
	if resp := api.Get("/api/auth/me"); resp.Code != http.StatusForbidden {
		t.Fatalf("got %d", resp.Code)
	}
}

func TestLogout(t *testing.T) {
	for name, p := range map[string]*domain.Principal{"authenticated": &adminP, "anonymous": nil} {
		t.Run(name, func(t *testing.T) {
			api := newAPI(t)
			if p != nil {
				withPrincipal(api, *p)
			}
			uc := &fakeAuth{}
			identityapi.RegisterAuth(api, uc, ttl)
			resp := api.Post("/api/auth/logout", map[string]any{})
			if resp.Code != http.StatusOK || resp.Body.Len() != 0 {
				t.Fatalf("got %d %q", resp.Code, resp.Body)
			}
			if got := resp.Header().Get("Set-Cookie"); got != "token=; HttpOnly; Secure; SameSite=Strict; Path=/; Max-Age=0" {
				t.Fatalf("cookie %q", got)
			}
			if !uc.logoutHit || (p == nil) != (uc.gotLogout == nil) {
				t.Fatalf("logout principal %+v", uc.gotLogout)
			}
		})
	}
}

func TestSetPassword(t *testing.T) {
	api := newAPI(t)
	uc := &fakeAuth{}
	identityapi.RegisterAuth(api, uc, ttl)
	resp := api.Post("/api/auth/set-password", map[string]any{"token": "abc", "password": "newpassword"})
	if resp.Code != http.StatusNoContent || resp.Body.Len() != 0 || uc.gotToken != "abc" || uc.gotPass != "newpassword" {
		t.Fatalf("got %d %s", resp.Code, resp.Body)
	}

	api = newAPI(t)
	identityapi.RegisterAuth(api, &fakeAuth{err: domain.ErrInvalidResetToken}, ttl)
	resp = api.Post("/api/auth/set-password", map[string]any{"token": "abc", "password": "newpassword"})
	if resp.Code != http.StatusBadRequest || !strings.Contains(resp.Body.String(), `"detail":"Token inválido, expirado ou já utilizado"`) {
		t.Fatalf("got %d %s", resp.Code, resp.Body)
	}
}

func TestForgotPasswordIs204(t *testing.T) {
	api := newAPI(t)
	uc := &fakeAuth{}
	identityapi.RegisterAuth(api, uc, ttl)
	resp := api.Post("/api/auth/forgot-password", map[string]any{"email": "a@b.com"})
	if resp.Code != http.StatusNoContent || resp.Body.Len() != 0 || uc.gotEmail != "a@b.com" {
		t.Fatalf("got %d %s", resp.Code, resp.Body)
	}
}

// ---- users ----

type fakeUsers struct {
	err       error
	query     domain.UserQuery
	students  bool
	input     domain.UserInput
	deleted   [2]int
	updatedID int
}

func (f *fakeUsers) List(_ context.Context, q domain.UserQuery) (domain.UserPage, error) {
	f.query = q
	return domain.NewUserPage([]domain.User{aliceUser}, q.Page, q.Size, 11), f.err
}

func (f *fakeUsers) Students(_ context.Context, q domain.UserQuery) (domain.UserPage, error) {
	f.query, f.students = q, true
	return domain.NewUserPage(nil, q.Page, q.Size, 0), f.err
}

func (f *fakeUsers) Get(context.Context, int) (domain.User, error) { return aliceUser, f.err }

func (f *fakeUsers) Create(_ context.Context, in domain.UserInput) (domain.User, error) {
	f.input = in
	return aliceUser, f.err
}

func (f *fakeUsers) Update(_ context.Context, id int, in domain.UserInput) (domain.User, error) {
	f.updatedID, f.input = id, in
	return aliceUser, f.err
}

func (f *fakeUsers) Delete(_ context.Context, id, requester int) error {
	f.deleted = [2]int{id, requester}
	return f.err
}

func usersAPI(t *testing.T, p *domain.Principal, uc *fakeUsers) humatest.TestAPI {
	t.Helper()
	api := newAPI(t)
	if p != nil {
		withPrincipal(api, *p)
	}
	identityapi.RegisterUsers(api, uc)
	return api
}

const aliceJSON = `{"id":7,"username":"alice","email":"alice@test.com","phoneNumber":null,"roleId":1,"roleName":"admin","ra":"RA1"}`

func TestListUsersDefaultsAndShape(t *testing.T) {
	uc := &fakeUsers{}
	resp := usersAPI(t, &professorP, uc).Get("/api/users")
	want := `{"content":[` + aliceJSON + `],"page":0,"size":10,"totalElements":11,"totalPages":2}`
	if resp.Code != http.StatusOK || trimmed(resp.Body.String()) != want {
		t.Fatalf("got %d %s", resp.Code, resp.Body)
	}
	if uc.query != (domain.UserQuery{Page: 0, Size: 10}) {
		t.Fatalf("query %+v", uc.query)
	}
}

func TestListUsersParams(t *testing.T) {
	uc := &fakeUsers{}
	resp := usersAPI(t, &adminP, uc).Get("/api/users?search_param=ana&page=2&size=5")
	if resp.Code != http.StatusOK || uc.query != (domain.UserQuery{Search: "ana", Page: 2, Size: 5}) {
		t.Fatalf("got %d %+v", resp.Code, uc.query)
	}
}

func TestListStudentsDefaultSize20(t *testing.T) {
	uc := &fakeUsers{}
	resp := usersAPI(t, &adminP, uc).Get("/api/users/students")
	want := `{"content":[],"page":0,"size":20,"totalElements":0,"totalPages":0}`
	if resp.Code != http.StatusOK || trimmed(resp.Body.String()) != want || !uc.students {
		t.Fatalf("got %d %s", resp.Code, resp.Body)
	}
}

func TestListUsersBadParams(t *testing.T) {
	for _, q := range []string{"size=101", "size=0", "page=-1", "search_param=" + strings.Repeat("a", 201), "page=x"} {
		resp := usersAPI(t, &adminP, &fakeUsers{}).Get("/api/users?" + q)
		if resp.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d %s", q, resp.Code, resp.Body)
		}
	}
	resp := usersAPI(t, &adminP, &fakeUsers{}).Get("/api/users/students?size=0")
	if !strings.Contains(resp.Body.String(), `"detail":"Page size must not be less than one"`) {
		t.Fatalf("got %s", resp.Body)
	}
}

func TestUsersPreAuthorize(t *testing.T) {
	tests := []struct {
		name   string
		p      *domain.Principal
		method string
		path   string
		want   int
	}{
		{"aluno list", &alunoP, http.MethodGet, "/api/users", 403},
		{"aluno students", &alunoP, http.MethodGet, "/api/users/students", 403},
		{"aluno get", &alunoP, http.MethodGet, "/api/users/7", 403},
		{"anonymous get", nil, http.MethodGet, "/api/users/7", 403},
		{"professor get", &professorP, http.MethodGet, "/api/users/7", 200},
		{"professor create", &professorP, http.MethodPost, "/api/users", 403},
		{"professor update", &professorP, http.MethodPut, "/api/users/7", 403},
		{"professor delete", &professorP, http.MethodDelete, "/api/users/7", 403},
	}
	body := map[string]any{"username": "a", "email": "a@b.com", "roleId": 1}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := usersAPI(t, tt.p, &fakeUsers{})
			var args []any
			if tt.method == http.MethodPost || tt.method == http.MethodPut {
				args = append(args, body)
			}
			resp := api.Do(tt.method, tt.path, args...)
			if resp.Code != tt.want {
				t.Fatalf("got %d %s", resp.Code, resp.Body)
			}
			if tt.want == 403 && !strings.Contains(resp.Body.String(), `"detail":"Access Denied"`) {
				t.Fatalf("body %s", resp.Body)
			}
		})
	}
}

func TestGetUser(t *testing.T) {
	resp := usersAPI(t, &adminP, &fakeUsers{}).Get("/api/users/7")
	if resp.Code != http.StatusOK || trimmed(resp.Body.String()) != aliceJSON {
		t.Fatalf("got %d %s", resp.Code, resp.Body)
	}
	resp = usersAPI(t, &adminP, &fakeUsers{err: &domain.NotFoundError{Resource: "User", ID: 9}}).Get("/api/users/9")
	if resp.Code != http.StatusNotFound || !strings.Contains(resp.Body.String(), `"detail":"User not found with id: 9"`) {
		t.Fatalf("got %d %s", resp.Code, resp.Body)
	}
}

func TestCreateUser(t *testing.T) {
	uc := &fakeUsers{}
	resp := usersAPI(t, &adminP, uc).Post("/api/users", map[string]any{
		"username": "alice", "email": "alice@test.com", "roleId": 1, "ra": nil, "phoneNumber": "119",
	})
	if resp.Code != http.StatusCreated || trimmed(resp.Body.String()) != aliceJSON {
		t.Fatalf("got %d %s", resp.Code, resp.Body)
	}
	in := uc.input
	if in.Username != "alice" || in.Email != "alice@test.com" || *in.RoleID != 1 || in.RA != nil || *in.PhoneNumber != "119" {
		t.Fatalf("input %+v", in)
	}
}

func TestCreateUserErrors(t *testing.T) {
	tests := []struct {
		err    error
		status int
		detail string
	}{
		{&domain.ValidationError{Field: "roleId", Message: "must not be null"}, 400, "roleId: must not be null"},
		{&domain.NotFoundError{Resource: "Role", ID: 99}, 404, "Role not found with id: 99"},
		{domain.ErrConflict, 409, "Já existe um documento com esse nome. Escolha um nome diferente."},
	}
	for _, tt := range tests {
		resp := usersAPI(t, &adminP, &fakeUsers{err: tt.err}).Post("/api/users", map[string]any{})
		if resp.Code != tt.status || !strings.Contains(resp.Body.String(), `"detail":"`+tt.detail+`"`) {
			t.Errorf("got %d %s", resp.Code, resp.Body)
		}
	}
}

func TestUpdateUser(t *testing.T) {
	uc := &fakeUsers{}
	resp := usersAPI(t, &adminP, uc).Put("/api/users/7", map[string]any{"username": "alice", "email": "a@b.com", "roleId": 1})
	if resp.Code != http.StatusOK || trimmed(resp.Body.String()) != aliceJSON || uc.updatedID != 7 {
		t.Fatalf("got %d %s", resp.Code, resp.Body)
	}
}

func TestDeleteUser(t *testing.T) {
	uc := &fakeUsers{}
	resp := usersAPI(t, &adminP, uc).Delete("/api/users/7")
	if resp.Code != http.StatusNoContent || resp.Body.Len() != 0 || uc.deleted != [2]int{7, 1} {
		t.Fatalf("got %d %s %v", resp.Code, resp.Body, uc.deleted)
	}
	tests := []struct {
		err    error
		status int
		detail string
	}{
		{&domain.ForbiddenError{Message: domain.SelfDeleteMessage}, 403, "Você não pode excluir sua própria conta."},
		{domain.ErrConflict, 409, "Já existe um documento com esse nome. Escolha um nome diferente."},
		{&domain.NotFoundError{Resource: "User", ID: 7}, 404, "User not found with id: 7"},
		{errors.New("boom"), 500, "An unexpected error occurred. Please contact support."},
	}
	for _, tt := range tests {
		resp := usersAPI(t, &adminP, &fakeUsers{err: tt.err}).Delete("/api/users/7")
		if resp.Code != tt.status || !strings.Contains(resp.Body.String(), `"detail":"`+tt.detail+`"`) {
			t.Errorf("got %d %s", resp.Code, resp.Body)
		}
	}
}

// The production router is the stdlib ServeMux (humago); /students must win
// over /{id} there too.
func TestStudentsRouteOnServeMux(t *testing.T) {
	api := humatest.Wrap(t, humago.New(http.NewServeMux(), rest.Config(false)))
	withPrincipal(api, adminP)
	uc := &fakeUsers{}
	identityapi.RegisterUsers(api, uc)
	if resp := api.Get("/api/users/students"); resp.Code != http.StatusOK || !uc.students {
		t.Fatalf("got %d %s", resp.Code, resp.Body)
	}
}

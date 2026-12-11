package identityapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2/humatest"

	"mural-uni.local/college-api-go/internal/adapter/rest"
	"mural-uni.local/college-api-go/internal/adapter/rest/handler/identityapi"
	"mural-uni.local/college-api-go/internal/domain"
)

func newAPI(t *testing.T) humatest.TestAPI {
	t.Helper()
	_, api := humatest.New(t, rest.Config(false))
	return api
}

func trimmed(s string) string { return strings.TrimSpace(s) }

// ---- roles ----

type fakeRoles struct {
	roles []domain.Role
	err   error
}

func (f fakeRoles) List(context.Context) ([]domain.Role, error) { return f.roles, f.err }

func TestRoles(t *testing.T) {
	api := newAPI(t)
	identityapi.RegisterRoles(api, fakeRoles{roles: []domain.Role{{ID: 1, Name: "admin"}, {ID: 2, Name: "aluno"}}})
	resp := api.Get("/api/roles")
	if resp.Code != http.StatusOK || trimmed(resp.Body.String()) != `[{"id":1,"name":"admin"},{"id":2,"name":"aluno"}]` {
		t.Fatalf("got %d %s", resp.Code, resp.Body)
	}
}

func TestRolesEmptyIsArray(t *testing.T) {
	api := newAPI(t)
	identityapi.RegisterRoles(api, fakeRoles{roles: []domain.Role{}})
	if got := trimmed(api.Get("/api/roles").Body.String()); got != "[]" {
		t.Fatalf("got %s", got)
	}
}

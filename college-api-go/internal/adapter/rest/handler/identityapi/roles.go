// Package identityapi exposes the identity use cases over HTTP (roles, auth,
// users).
package identityapi

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"mural-uni.local/college-api-go/internal/adapter/rest"
	"mural-uni.local/college-api-go/internal/domain"
)

// RoleLister is the role use case.
type RoleLister interface {
	List(ctx context.Context) ([]domain.Role, error)
}

// RoleDTO is the JSON shape of a role.
type RoleDTO struct {
	ID   int    `json:"id" example:"1"`
	Name string `json:"name" example:"admin"`
}

type roleListOutput struct {
	Body []RoleDTO
}

// RegisterRoles adds GET /api/roles.
func RegisterRoles(api huma.API, uc RoleLister) {
	huma.Register(api, huma.Operation{
		OperationID: "list-roles",
		Method:      http.MethodGet,
		Path:        "/api/roles",
		Summary:     "List roles",
		Description: "Available to admin, professor and aluno.",
		Tags:        []string{"Roles"},
		Errors:      []int{http.StatusForbidden},
		Security:    rest.Secured(),
	}, func(ctx context.Context, _ *struct{}) (*roleListOutput, error) {
		roles, err := uc.List(ctx)
		if err != nil {
			return nil, rest.MapError(err)
		}
		out := make([]RoleDTO, len(roles))
		for i, r := range roles {
			out[i] = RoleDTO{ID: r.ID, Name: r.Name}
		}
		return &roleListOutput{Body: out}, nil
	})
}

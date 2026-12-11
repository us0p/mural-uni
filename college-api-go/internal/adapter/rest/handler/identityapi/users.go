package identityapi

import (
	"context"
	"net/http"
	"slices"

	"github.com/danielgtaylor/huma/v2"

	"mural-uni.local/college-api-go/internal/adapter/rest"
	"mural-uni.local/college-api-go/internal/adapter/rest/middleware"
	"mural-uni.local/college-api-go/internal/domain"
)

// UserUseCase is the user-management use case.
type UserUseCase interface {
	List(ctx context.Context, q domain.UserQuery) (domain.UserPage, error)
	Students(ctx context.Context, q domain.UserQuery) (domain.UserPage, error)
	Get(ctx context.Context, id int) (domain.User, error)
	Create(ctx context.Context, in domain.UserInput) (domain.User, error)
	Update(ctx context.Context, id int, in domain.UserInput) (domain.User, error)
	Delete(ctx context.Context, id, requesterID int) error
}

// UserDTO is the JSON shape of a user (legacy UserResponse).
type UserDTO struct {
	ID          int     `json:"id" example:"7"`
	Username    string  `json:"username" example:"maria"`
	Email       string  `json:"email" example:"maria@example.com"`
	PhoneNumber *string `json:"phoneNumber"`
	RoleID      int     `json:"roleId" example:"3"`
	RoleName    string  `json:"roleName" example:"aluno"`
	RA          *string `json:"ra"`
}

// UserPageDTO is a page of users.
type UserPageDTO struct {
	Content       []UserDTO `json:"content" nullable:"false"`
	Page          int       `json:"page"`
	Size          int       `json:"size"`
	TotalElements int64     `json:"totalElements"`
	TotalPages    int       `json:"totalPages"`
}

// UserRequest is the create/update body (legacy UserRequest). Limits are
// enforced by the domain with the legacy messages.
type UserRequest struct {
	_           struct{} `additionalProperties:"true"`
	Username    *string  `json:"username" required:"false" doc:"Required, at most 20 characters" example:"maria"`
	RoleID      *int     `json:"roleId" required:"false" doc:"Required" example:"3"`
	RA          *string  `json:"ra" required:"false" doc:"At most 10 characters"`
	Email       *string  `json:"email" required:"false" doc:"Required, well-formed, at most 254 characters" example:"maria@example.com"`
	PhoneNumber *string  `json:"phoneNumber" required:"false" doc:"At most 20 characters"`
}

func (r UserRequest) input() domain.UserInput {
	return domain.UserInput{
		Username: deref(r.Username), Email: deref(r.Email), PhoneNumber: r.PhoneNumber, RA: r.RA, RoleID: r.RoleID,
	}
}

type userListInput struct {
	Search string `query:"search_param" maxLength:"200" doc:"Matches email, phone number or role name"`
	Page   int    `query:"page" default:"0" minimum:"0" maximum:"2147483647"`
	Size   int    `query:"size" default:"10" maximum:"100"`
}

type studentListInput struct {
	Search string `query:"search_param" maxLength:"200" doc:"Matches username, email or RA"`
	Page   int    `query:"page" default:"0" minimum:"0" maximum:"2147483647"`
	Size   int    `query:"size" default:"20" maximum:"100"`
}

type userIDInput struct {
	ID int `path:"id" doc:"User id"`
}

type userCreateInput struct{ Body UserRequest }

type userUpdateInput struct {
	ID   int `path:"id" doc:"User id"`
	Body UserRequest
}

type userPageOutput struct{ Body UserPageDTO }

type userOutput struct{ Body UserDTO }

const (
	usersPath = "/api/users"
	userPath  = usersPath + "/{id}"
	usersTag  = "Users"
)

func toUserDTO(u domain.User) UserDTO {
	return UserDTO{
		ID: u.ID, Username: u.Username, Email: u.Email, PhoneNumber: u.PhoneNumber,
		RoleID: u.Role.ID, RoleName: u.Role.Name, RA: u.RA,
	}
}

// requireRole reproduces the controller's @PreAuthorize(hasAnyAuthority(...)).
func requireRole(ctx context.Context, roles ...string) (domain.Principal, error) {
	p, ok := middleware.PrincipalFrom(ctx)
	if !ok || !slices.Contains(roles, p.Role) {
		return domain.Principal{}, rest.MapError(domain.ErrForbidden)
	}
	return p, nil
}

// pageQuery reproduces PageRequest.of's size check.
func pageQuery(search string, page, size int) (domain.UserQuery, error) {
	if size < 1 {
		return domain.UserQuery{}, huma.Error400BadRequest("Page size must not be less than one")
	}
	return domain.UserQuery{Search: search, Page: page, Size: size}, nil
}

func pageOut(p domain.UserPage, err error) (*userPageOutput, error) {
	if err != nil {
		return nil, rest.MapError(err)
	}
	content := make([]UserDTO, len(p.Content))
	for i, u := range p.Content {
		content[i] = toUserDTO(u)
	}
	return &userPageOutput{Body: UserPageDTO{
		Content: content, Page: p.Page, Size: p.Size, TotalElements: p.TotalElements, TotalPages: p.TotalPages,
	}}, nil
}

func userOut(u domain.User, err error) (*userOutput, error) {
	if err != nil {
		return nil, rest.MapError(err)
	}
	return &userOutput{Body: toUserDTO(u)}, nil
}

// RegisterUsers adds the /api/users routes. Reads require admin or professor,
// writes require admin.
func RegisterUsers(api huma.API, uc UserUseCase) {
	huma.Register(api, huma.Operation{
		OperationID: "list-users", Method: http.MethodGet, Path: usersPath,
		Summary: "List users with optional search and pagination", Description: "Requires admin or professor.",
		Tags: []string{usersTag}, Security: rest.Secured(),
		Errors: []int{http.StatusBadRequest, http.StatusForbidden},
	}, func(ctx context.Context, in *userListInput) (*userPageOutput, error) {
		if _, err := requireRole(ctx, domain.RoleAdmin, domain.RoleProfessor); err != nil {
			return nil, err
		}
		q, err := pageQuery(in.Search, in.Page, in.Size)
		if err != nil {
			return nil, err
		}
		return pageOut(uc.List(ctx, q))
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-students", Method: http.MethodGet, Path: usersPath + "/students",
		Summary:     "List alunos with optional search by username, email, or RA",
		Description: "Requires admin or professor.",
		Tags:        []string{usersTag}, Security: rest.Secured(),
		Errors: []int{http.StatusBadRequest, http.StatusForbidden},
	}, func(ctx context.Context, in *studentListInput) (*userPageOutput, error) {
		if _, err := requireRole(ctx, domain.RoleAdmin, domain.RoleProfessor); err != nil {
			return nil, err
		}
		q, err := pageQuery(in.Search, in.Page, in.Size)
		if err != nil {
			return nil, err
		}
		return pageOut(uc.Students(ctx, q))
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-user", Method: http.MethodGet, Path: userPath,
		Summary: "Get a user by ID", Description: "Requires admin or professor.",
		Tags: []string{usersTag}, Security: rest.Secured(),
		Errors: []int{http.StatusForbidden, http.StatusNotFound},
	}, func(ctx context.Context, in *userIDInput) (*userOutput, error) {
		if _, err := requireRole(ctx, domain.RoleAdmin, domain.RoleProfessor); err != nil {
			return nil, err
		}
		return userOut(uc.Get(ctx, in.ID))
	})

	huma.Register(api, huma.Operation{
		OperationID: "create-user", Method: http.MethodPost, Path: usersPath,
		Summary:     "Create a user — sends a set-password email",
		Description: "Requires admin. The email is sent after the user is stored; email failures do not fail the request.",
		Tags:        []string{usersTag}, Security: rest.Secured(), DefaultStatus: http.StatusCreated,
		Errors: []int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusConflict},
	}, func(ctx context.Context, in *userCreateInput) (*userOutput, error) {
		if _, err := requireRole(ctx, domain.RoleAdmin); err != nil {
			return nil, err
		}
		return userOut(uc.Create(ctx, in.Body.input()))
	})

	huma.Register(api, huma.Operation{
		OperationID: "update-user", Method: http.MethodPut, Path: userPath,
		Summary: "Update a user", Description: "Requires admin.",
		Tags: []string{usersTag}, Security: rest.Secured(),
		Errors: []int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusConflict},
	}, func(ctx context.Context, in *userUpdateInput) (*userOutput, error) {
		if _, err := requireRole(ctx, domain.RoleAdmin); err != nil {
			return nil, err
		}
		return userOut(uc.Update(ctx, in.ID, in.Body.input()))
	})

	huma.Register(api, huma.Operation{
		OperationID: "delete-user", Method: http.MethodDelete, Path: userPath,
		Summary:     "Delete a user",
		Description: "Requires admin. Deleting your own account is forbidden (403); a user who is still a document recipient cannot be deleted (409).",
		Tags:        []string{usersTag}, Security: rest.Secured(), DefaultStatus: http.StatusNoContent,
		Errors: []int{http.StatusForbidden, http.StatusNotFound, http.StatusConflict},
	}, func(ctx context.Context, in *userIDInput) (*struct{}, error) {
		p, err := requireRole(ctx, domain.RoleAdmin)
		if err != nil {
			return nil, err
		}
		return nil, rest.MapError(uc.Delete(ctx, in.ID, p.UserID))
	})
}

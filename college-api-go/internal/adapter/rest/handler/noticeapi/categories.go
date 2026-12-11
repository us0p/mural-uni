// Package noticeapi exposes the notice-module use cases over HTTP (categories,
// notices, aluno portal, stats).
package noticeapi

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"mural-uni.local/college-api-go/internal/adapter/rest"
	"mural-uni.local/college-api-go/internal/domain"
)

// CategoryUseCase is the notice-category use case.
type CategoryUseCase interface {
	List(ctx context.Context) ([]domain.NoticeCategory, error)
	Get(ctx context.Context, id int) (domain.NoticeCategory, error)
	Create(ctx context.Context, name string) (domain.NoticeCategory, error)
	Update(ctx context.Context, id int, name string) (domain.NoticeCategory, error)
	Delete(ctx context.Context, id int) error
}

// CategoryDTO is the JSON shape of a notice category.
type CategoryDTO struct {
	ID   int    `json:"id" example:"1"`
	Name string `json:"name" example:"evento"`
}

// CategoryRequest is the create/update body (legacy NoticeCategoryRequest).
// maxLength documents the limit; the domain enforces it.
type CategoryRequest struct {
	Name string `json:"name" maxLength:"20" example:"evento" doc:"Unique category name, 1-20 characters"`
}

const (
	categoriesPath = "/api/notice-categories"
	categoryPath   = categoriesPath + "/{id}"
	categoriesTag  = "Notice categories"
)

type categoryIDInput struct {
	ID int `path:"id" doc:"Category id"`
}

type categoryCreateInput struct {
	Body CategoryRequest
}

type categoryUpdateInput struct {
	ID   int `path:"id" doc:"Category id"`
	Body CategoryRequest
}

type categoryListOutput struct {
	Body []CategoryDTO
}

type categoryOutput struct {
	Body CategoryDTO
}

func toCategoryDTO(c domain.NoticeCategory) CategoryDTO { return CategoryDTO{ID: c.ID, Name: c.Name} }

func categoryOut(c domain.NoticeCategory, err error) (*categoryOutput, error) {
	if err != nil {
		return nil, rest.MapError(err)
	}
	return &categoryOutput{Body: toCategoryDTO(c)}, nil
}

// RegisterCategories adds the /api/notice-categories routes. Reads are public;
// writes require admin or professor (enforced by the access rules).
func RegisterCategories(api huma.API, uc CategoryUseCase) {
	huma.Register(api, huma.Operation{
		OperationID: "list-notice-categories", Method: http.MethodGet, Path: categoriesPath,
		Summary: "List notice categories", Tags: []string{categoriesTag},
	}, func(ctx context.Context, _ *struct{}) (*categoryListOutput, error) {
		cats, err := uc.List(ctx)
		if err != nil {
			return nil, rest.MapError(err)
		}
		out := make([]CategoryDTO, len(cats))
		for i, c := range cats {
			out[i] = toCategoryDTO(c)
		}
		return &categoryListOutput{Body: out}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-notice-category", Method: http.MethodGet, Path: categoryPath,
		Summary: "Get a notice category", Tags: []string{categoriesTag},
		Errors: []int{http.StatusNotFound},
	}, func(ctx context.Context, in *categoryIDInput) (*categoryOutput, error) {
		return categoryOut(uc.Get(ctx, in.ID))
	})

	huma.Register(api, huma.Operation{
		OperationID: "create-notice-category", Method: http.MethodPost, Path: categoriesPath,
		Summary: "Create a notice category", Description: "Requires admin or professor.",
		Tags: []string{categoriesTag}, DefaultStatus: http.StatusCreated, Security: rest.Secured(),
		Errors: []int{http.StatusBadRequest, http.StatusForbidden, http.StatusConflict},
	}, func(ctx context.Context, in *categoryCreateInput) (*categoryOutput, error) {
		return categoryOut(uc.Create(ctx, in.Body.Name))
	})

	huma.Register(api, huma.Operation{
		OperationID: "update-notice-category", Method: http.MethodPut, Path: categoryPath,
		Summary: "Rename a notice category", Description: "Requires admin or professor.",
		Tags: []string{categoriesTag}, Security: rest.Secured(),
		Errors: []int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusConflict},
	}, func(ctx context.Context, in *categoryUpdateInput) (*categoryOutput, error) {
		return categoryOut(uc.Update(ctx, in.ID, in.Body.Name))
	})

	huma.Register(api, huma.Operation{
		OperationID: "delete-notice-category", Method: http.MethodDelete, Path: categoryPath,
		Summary:     "Delete a notice category",
		Description: "Requires admin or professor. Fails with 409 while notices use the category.",
		Tags:        []string{categoriesTag}, DefaultStatus: http.StatusNoContent, Security: rest.Secured(),
		Errors: []int{http.StatusForbidden, http.StatusNotFound, http.StatusConflict},
	}, func(ctx context.Context, in *categoryIDInput) (*struct{}, error) {
		return nil, rest.MapError(uc.Delete(ctx, in.ID))
	})
}

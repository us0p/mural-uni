// Package category implements the notice-category use cases.
package category

import (
	"context"
	"errors"

	"mural-uni.local/college-api-go/internal/domain"
)

// resource is the entity name used in not-found messages (legacy wording).
const resource = "NoticeCategory"

// Repository persists categories. It returns domain.ErrNotFound for unknown
// ids and domain.ErrConflict for unique/foreign-key violations (duplicate
// name, or a category still referenced by notices on delete).
type Repository interface {
	ListCategories(ctx context.Context) ([]domain.NoticeCategory, error)
	GetCategory(ctx context.Context, id int) (domain.NoticeCategory, error)
	CreateCategory(ctx context.Context, name string) (domain.NoticeCategory, error)
	UpdateCategory(ctx context.Context, id int, name string) (domain.NoticeCategory, error)
	DeleteCategory(ctx context.Context, id int) error
}

// Service implements the category use cases.
type Service struct{ repo Repository }

// NewService returns a Service.
func NewService(repo Repository) *Service { return &Service{repo: repo} }

// List returns every category (never nil).
func (s *Service) List(ctx context.Context) ([]domain.NoticeCategory, error) {
	cats, err := s.repo.ListCategories(ctx)
	if err != nil {
		return nil, err
	}
	if cats == nil {
		cats = []domain.NoticeCategory{}
	}
	return cats, nil
}

// Get returns one category.
func (s *Service) Get(ctx context.Context, id int) (domain.NoticeCategory, error) {
	c, err := s.repo.GetCategory(ctx, id)
	return c, withID(err, id)
}

// Create validates and inserts a category.
func (s *Service) Create(ctx context.Context, name string) (domain.NoticeCategory, error) {
	if err := domain.ValidateCategoryName(name); err != nil {
		return domain.NoticeCategory{}, err
	}
	return s.repo.CreateCategory(ctx, name)
}

// Update validates and renames a category.
func (s *Service) Update(ctx context.Context, id int, name string) (domain.NoticeCategory, error) {
	if err := domain.ValidateCategoryName(name); err != nil {
		return domain.NoticeCategory{}, err
	}
	c, err := s.repo.UpdateCategory(ctx, id, name)
	return c, withID(err, id)
}

// Delete removes a category; subscriptions cascade in the database.
func (s *Service) Delete(ctx context.Context, id int) error {
	return withID(s.repo.DeleteCategory(ctx, id), id)
}

func withID(err error, id int) error {
	if errors.Is(err, domain.ErrNotFound) {
		return &domain.NotFoundError{Resource: resource, ID: id}
	}
	return err
}

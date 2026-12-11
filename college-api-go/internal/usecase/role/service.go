// Package role lists the roles catalog.
package role

import (
	"context"

	"mural-uni.local/college-api-go/internal/domain"
)

// Repository reads roles.
type Repository interface {
	ListRoles(ctx context.Context) ([]domain.Role, error)
}

// Service implements the role use cases.
type Service struct{ repo Repository }

// NewService returns a Service.
func NewService(repo Repository) *Service { return &Service{repo: repo} }

// List returns every role (never nil).
func (s *Service) List(ctx context.Context) ([]domain.Role, error) {
	roles, err := s.repo.ListRoles(ctx)
	if err != nil {
		return nil, err
	}
	if roles == nil {
		roles = []domain.Role{}
	}
	return roles, nil
}

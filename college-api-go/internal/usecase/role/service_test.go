package role_test

import (
	"context"
	"errors"
	"testing"

	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/role"
)

type fakeRepo struct {
	roles []domain.Role
	err   error
}

func (f fakeRepo) ListRoles(context.Context) ([]domain.Role, error) { return f.roles, f.err }

func TestListNeverNil(t *testing.T) {
	roles, err := role.NewService(fakeRepo{}).List(context.Background())
	if err != nil || roles == nil || len(roles) != 0 {
		t.Fatalf("got %v %v", roles, err)
	}
}

func TestListPassesThrough(t *testing.T) {
	want := []domain.Role{{ID: 1, Name: domain.RoleAdmin}}
	roles, err := role.NewService(fakeRepo{roles: want}).List(context.Background())
	if err != nil || len(roles) != 1 || roles[0] != want[0] {
		t.Fatalf("got %v %v", roles, err)
	}
	boom := errors.New("boom")
	if _, err := role.NewService(fakeRepo{err: boom}).List(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
}

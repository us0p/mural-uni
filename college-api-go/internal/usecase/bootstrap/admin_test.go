package bootstrap_test

import (
	"context"
	"errors"
	"testing"

	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/bootstrap"
)

var ctx = context.Background()

func ptr[T any](v T) *T { return &v }

type memUsers struct {
	items   map[string]domain.User
	updates int
	inserts int
}

func (m *memUsers) UserByUsername(_ context.Context, n string) (domain.User, error) {
	u, ok := m.items[n]
	if !ok {
		return domain.User{}, domain.ErrNotFound
	}
	return u, nil
}

func (m *memUsers) UpdatePasswordHash(_ context.Context, id int, h string) error {
	m.updates++
	for n, u := range m.items {
		if u.ID == id {
			u.PasswordHash = &h
			m.items[n] = u
		}
	}
	return nil
}

func (m *memUsers) InsertUser(_ context.Context, u domain.User) (int, error) {
	m.inserts++
	u.ID = 100
	m.items[u.Username] = u
	return u.ID, nil
}

type memRoles struct{ missing bool }

func (r memRoles) RoleByName(_ context.Context, n string) (domain.Role, error) {
	if r.missing || n != "admin" {
		return domain.Role{}, domain.ErrNotFound
	}
	return domain.Role{ID: 1, Name: "admin"}, nil
}

type plainHasher struct{}

func (plainHasher) Hash(p string) (string, error) { return "h:" + p, nil }
func (plainHasher) Matches(p, h string) bool      { return h == "h:"+p }

var admin = bootstrap.Admin{Username: "admin", Email: "admin@x.com", Password: "pw"}

func TestCreatesAdminWhenMissing(t *testing.T) {
	users := &memUsers{items: map[string]domain.User{}}
	if err := bootstrap.NewAdminSeeder(users, memRoles{}, plainHasher{}).Seed(ctx, admin); err != nil {
		t.Fatal(err)
	}
	u := users.items["admin"]
	if u.Email != "admin@x.com" || u.Role.ID != 1 || *u.PasswordHash != "h:pw" {
		t.Fatalf("user %+v", u)
	}
	// Idempotent: a second run changes nothing.
	if err := bootstrap.NewAdminSeeder(users, memRoles{}, plainHasher{}).Seed(ctx, admin); err != nil {
		t.Fatal(err)
	}
	if users.inserts != 1 || users.updates != 0 {
		t.Fatalf("inserts %d updates %d", users.inserts, users.updates)
	}
}

func TestSyncsPassword(t *testing.T) {
	for name, hash := range map[string]*string{"stale": ptr("h:old"), "none": nil} {
		t.Run(name, func(t *testing.T) {
			users := &memUsers{items: map[string]domain.User{"admin": {ID: 5, Username: "admin", PasswordHash: hash}}}
			if err := bootstrap.NewAdminSeeder(users, memRoles{}, plainHasher{}).Seed(ctx, admin); err != nil {
				t.Fatal(err)
			}
			if *users.items["admin"].PasswordHash != "h:pw" || users.inserts != 0 {
				t.Fatalf("%+v", users.items["admin"])
			}
		})
	}
}

func TestSkipsWhenUnset(t *testing.T) {
	users := &memUsers{items: map[string]domain.User{}}
	for _, a := range []bootstrap.Admin{{}, {Username: "admin"}, {Password: "pw"}} {
		if err := bootstrap.NewAdminSeeder(users, memRoles{}, plainHasher{}).Seed(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	if users.inserts != 0 {
		t.Fatal("must skip")
	}
}

func TestMissingAdminRole(t *testing.T) {
	users := &memUsers{items: map[string]domain.User{}}
	err := bootstrap.NewAdminSeeder(users, memRoles{missing: true}, plainHasher{}).Seed(ctx, admin)
	if err == nil || users.inserts != 0 {
		t.Fatalf("got %v", err)
	}
	if errors.Is(err, domain.ErrNotFound) {
		t.Fatal("should be a descriptive startup error")
	}
}

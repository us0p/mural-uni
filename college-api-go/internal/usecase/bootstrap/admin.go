// Package bootstrap seeds the administrator account at startup (legacy
// AdminUserBootstrap).
package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"mural-uni.local/college-api-go/internal/domain"
)

// Users reads and writes users. UserByUsername returns domain.ErrNotFound.
type Users interface {
	UserByUsername(ctx context.Context, username string) (domain.User, error)
	UpdatePasswordHash(ctx context.Context, userID int, hash string) error
	InsertUser(ctx context.Context, u domain.User) (int, error)
}

// Roles finds roles by name (domain.ErrNotFound when missing).
type Roles interface {
	RoleByName(ctx context.Context, name string) (domain.Role, error)
}

// PasswordHasher hashes and checks passwords.
type PasswordHasher interface {
	Hash(password string) (string, error)
	Matches(password, hash string) bool
}

// Admin is the account to ensure (APP_ADMIN_USERNAME, _EMAIL, _PASSWORD).
type Admin struct {
	Username string
	Email    string
	Password string
}

// AdminSeeder creates the admin user or syncs its password.
type AdminSeeder struct {
	users  Users
	roles  Roles
	hasher PasswordHasher
}

// NewAdminSeeder returns an AdminSeeder.
func NewAdminSeeder(users Users, roles Roles, hasher PasswordHasher) *AdminSeeder {
	return &AdminSeeder{users: users, roles: roles, hasher: hasher}
}

// Seed is idempotent. When the user exists and its password does not match
// (or it has none), the hash is replaced; otherwise nothing changes. When it
// does not exist it is created with the admin role. Nothing happens when the
// username or password is unset. Like Java it never fails startup: errors are
// logged and returned for tests.
func (s *AdminSeeder) Seed(ctx context.Context, admin Admin) error {
	if admin.Username == "" || admin.Password == "" {
		slog.InfoContext(ctx, "admin bootstrap skipped: APP_ADMIN_USERNAME or APP_ADMIN_PASSWORD unset")
		return nil
	}
	err := s.seed(ctx, admin)
	if err != nil {
		slog.ErrorContext(ctx, "admin bootstrap failed", "err", err)
	}
	return err
}

func (s *AdminSeeder) seed(ctx context.Context, admin Admin) error {
	user, err := s.users.UserByUsername(ctx, admin.Username)
	switch {
	case err == nil:
		if user.PasswordHash != nil && s.hasher.Matches(admin.Password, *user.PasswordHash) {
			return nil
		}
		hash, err := s.hasher.Hash(admin.Password)
		if err != nil {
			return err
		}
		if err := s.users.UpdatePasswordHash(ctx, user.ID, hash); err != nil {
			return err
		}
		slog.InfoContext(ctx, "admin user password synced from env", "username", admin.Username)
		return nil
	case !errors.Is(err, domain.ErrNotFound):
		return err
	}

	role, err := s.roles.RoleByName(ctx, domain.RoleAdmin)
	if errors.Is(err, domain.ErrNotFound) {
		return errors.New("admin role not found — ensure migrations have run")
	}
	if err != nil {
		return err
	}
	hash, err := s.hasher.Hash(admin.Password)
	if err != nil {
		return err
	}
	if _, err := s.users.InsertUser(ctx, domain.User{
		Username: admin.Username, Email: admin.Email, Role: role, PasswordHash: &hash, TokenVersion: 1,
	}); err != nil {
		return fmt.Errorf("create admin user: %w", err)
	}
	slog.InfoContext(ctx, "admin user created", "username", admin.Username)
	return nil
}

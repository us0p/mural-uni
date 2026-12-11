// Package identitydb implements the identity ports (users, roles, access rules,
// password reset tokens) on PostgreSQL.
package identitydb

import (
	"context"

	"mural-uni.local/college-api-go/internal/adapter/postgres"

	"github.com/jackc/pgx/v5"

	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/authn"
	"mural-uni.local/college-api-go/internal/usecase/role"
)

var (
	_ role.Repository          = (*RoleRepository)(nil)
	_ authn.TokenVersionReader = (*UserRepository)(nil)
)

// RoleRepository reads the roles table.
type RoleRepository struct{ db postgres.DB }

// NewRoleRepository returns a RoleRepository.
func NewRoleRepository(db postgres.DB) *RoleRepository { return &RoleRepository{db: db} }

// ListRoles returns all roles in id (insertion) order, as JPA findAll did.
func (r *RoleRepository) ListRoles(ctx context.Context) ([]domain.Role, error) {
	rows, err := r.db.Query(ctx, `SELECT id, name FROM roles ORDER BY id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Role, error) {
		var x domain.Role
		err := row.Scan(&x.ID, &x.Name)
		return x, err
	})
}

// UserRepository reads the users table.
type UserRepository struct{ db postgres.DB }

// NewUserRepository returns a UserRepository.
func NewUserRepository(db postgres.DB) *UserRepository { return &UserRepository{db: db} }

// TokenVersion returns users.token_version or domain.ErrNotFound.
func (r *UserRepository) TokenVersion(ctx context.Context, userID int) (int, error) {
	var v int
	err := r.db.QueryRow(ctx, `SELECT token_version FROM users WHERE id = $1`, userID).Scan(&v)
	return v, postgres.Classify(err)
}

// AccessRuleRepository reads route_access_rules.
type AccessRuleRepository struct{ db postgres.DB }

// NewAccessRuleRepository returns an AccessRuleRepository.
func NewAccessRuleRepository(db postgres.DB) *AccessRuleRepository {
	return &AccessRuleRepository{db: db}
}

// ListAccessRules returns the rules ordered as the Java loader did, with id as
// a deterministic tie-breaker.
func (r *AccessRuleRepository) ListAccessRules(ctx context.Context) ([]domain.AccessRule, error) {
	rows, err := r.db.Query(ctx, `
		SELECT path_pattern, COALESCE(http_method, ''), allowed_roles, priority
		FROM route_access_rules
		ORDER BY priority DESC, id ASC`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.AccessRule, error) {
		var x domain.AccessRule
		err := row.Scan(&x.Pattern, &x.Method, &x.AllowedRoles, &x.Priority)
		return x, err
	})
}

package main

import (
	"context"

	"github.com/danielgtaylor/huma/v2"

	"mural-uni.local/college-api-go/internal/adapter/postgres/identitydb"
	"mural-uni.local/college-api-go/internal/adapter/rest/handler/identityapi"
	"mural-uni.local/college-api-go/internal/infrastructure/password"
	"mural-uni.local/college-api-go/internal/usecase/auth"
	"mural-uni.local/college-api-go/internal/usecase/bootstrap"
	"mural-uni.local/college-api-go/internal/usecase/role"
	"mural-uni.local/college-api-go/internal/usecase/user"
)

// wireIdentity wires auth, users, roles, password reset and the admin
// bootstrap. Owned by the identity module.
func wireIdentity(ctx context.Context, a *app) error {
	users := identitydb.NewUserRepository(a.pool)
	roleRepo := identitydb.NewRoleRepository(a.pool)
	resets := identitydb.NewResetTokenRepository(a.pool)
	hasher := password.New()

	// Like Java's ApplicationReadyEvent listener: never fails startup.
	_ = bootstrap.NewAdminSeeder(users, roleRepo, hasher).Seed(ctx, bootstrap.Admin{
		Username: a.cfg.AdminUsername, Email: a.cfg.AdminEmail, Password: a.cfg.AdminPassword,
	})

	roles := role.NewService(roleRepo)
	authSvc := auth.NewService(users, resets, a.tokens, hasher, a.mailer, a.tx, auth.Config{
		FrontendURL: a.cfg.FrontendURL, ResetTokenExpiry: a.cfg.PasswordResetTokenExpiry,
	})
	userSvc := user.NewService(users, roleRepo, resets, a.mailer, a.tx, user.Config{
		FrontendURL: a.cfg.FrontendURL, ResetTokenExpiry: a.cfg.PasswordResetTokenExpiry,
	})

	a.routes = append(a.routes, func(api huma.API) {
		identityapi.RegisterRoles(api, roles)
		identityapi.RegisterAuth(api, authSvc, a.tokens.TTL())
		identityapi.RegisterUsers(api, userSvc)
	})
	return nil
}

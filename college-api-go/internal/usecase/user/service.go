// Package user implements user management (legacy UserService).
package user

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"mural-uni.local/college-api-go/internal/domain"
)

// Users persists users. Lookups return domain.ErrNotFound; unique and
// foreign-key violations return domain.ErrConflict.
type Users interface {
	// ListUsers searches email, phone number and role name.
	ListUsers(ctx context.Context, q domain.UserQuery) ([]domain.User, int64, error)
	// ListStudents returns users whose role is exactly "aluno", searching
	// username, email and RA.
	ListStudents(ctx context.Context, q domain.UserQuery) ([]domain.User, int64, error)
	UserByID(ctx context.Context, id int) (domain.User, error)
	// InsertUser stores u (without a password) and returns its id.
	InsertUser(ctx context.Context, u domain.User) (int, error)
	// UpdateUser overwrites username, email, phone number, RA and role.
	UpdateUser(ctx context.Context, u domain.User) error
	// DeleteUser removes a user; it returns domain.ErrNotFound when no row matched.
	DeleteUser(ctx context.Context, id int) error
}

// Roles reads the roles catalog.
type Roles interface {
	RoleByID(ctx context.Context, id int) (domain.Role, error)
}

// ResetTokens stores password tokens.
type ResetTokens interface {
	CreateResetToken(ctx context.Context, t domain.PasswordResetToken) error
}

// Mailer sends one HTML email.
type Mailer interface {
	Send(ctx context.Context, to, subject, html string) error
}

// TxRunner runs fn in one database transaction.
type TxRunner interface {
	WithinTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// Config holds the settings of the set-password email.
type Config struct {
	FrontendURL      string
	ResetTokenExpiry time.Duration
}

// Service implements the user use cases.
type Service struct {
	users  Users
	roles  Roles
	resets ResetTokens
	mailer Mailer
	tx     TxRunner
	cfg    Config

	now      func() time.Time
	rawToken func() (string, error)
}

// NewService returns a Service.
func NewService(users Users, roles Roles, resets ResetTokens, mailer Mailer, tx TxRunner, cfg Config) *Service {
	return &Service{
		users: users, roles: roles, resets: resets, mailer: mailer, tx: tx, cfg: cfg,
		now: time.Now, rawToken: domain.NewRawResetToken,
	}
}

// WithClock replaces time.Now (tests).
func (s *Service) WithClock(now func() time.Time) *Service { s.now = now; return s }

// WithTokenSource replaces the random token generator (tests).
func (s *Service) WithTokenSource(f func() (string, error)) *Service { s.rawToken = f; return s }

// List returns a page of users filtered by email, phone or role name.
func (s *Service) List(ctx context.Context, q domain.UserQuery) (domain.UserPage, error) {
	users, total, err := s.users.ListUsers(ctx, q)
	if err != nil {
		return domain.UserPage{}, err
	}
	return domain.NewUserPage(users, q.Page, q.Size, total), nil
}

// Students returns a page of alunos filtered by username, email or RA.
func (s *Service) Students(ctx context.Context, q domain.UserQuery) (domain.UserPage, error) {
	users, total, err := s.users.ListStudents(ctx, q)
	if err != nil {
		return domain.UserPage{}, err
	}
	return domain.NewUserPage(users, q.Page, q.Size, total), nil
}

// Get returns one user.
func (s *Service) Get(ctx context.Context, id int) (domain.User, error) {
	u, err := s.users.UserByID(ctx, id)
	return u, notFound(err, "User", id)
}

// Create stores a user without a password, then (outside the transaction, so
// a failure never undoes the user) emails a set-password link. Email and
// token failures are logged and swallowed.
func (s *Service) Create(ctx context.Context, in domain.UserInput) (domain.User, error) {
	if err := in.Validate(); err != nil {
		return domain.User{}, err
	}
	var u domain.User
	err := s.tx.WithinTx(ctx, func(ctx context.Context) error {
		role, err := s.roles.RoleByID(ctx, *in.RoleID)
		if err != nil {
			return notFound(err, "Role", *in.RoleID)
		}
		u = domain.User{
			Username: in.Username, Email: in.Email, PhoneNumber: in.PhoneNumber, RA: in.RA,
			Role: role, TokenVersion: 1,
		}
		u.ID, err = s.users.InsertUser(ctx, u)
		return err
	})
	if err != nil {
		return domain.User{}, err
	}
	if err := s.sendSetPasswordEmail(ctx, u); err != nil {
		slog.WarnContext(ctx, "failed to send set-password email", "userId", u.ID, "err", err)
	}
	return u, nil
}

func (s *Service) sendSetPasswordEmail(ctx context.Context, u domain.User) error {
	raw, err := s.rawToken()
	if err != nil {
		return err
	}
	err = s.resets.CreateResetToken(ctx, domain.PasswordResetToken{
		UserID:    u.ID,
		TokenHash: domain.HashResetToken(raw),
		ExpiresAt: s.now().Add(s.cfg.ResetTokenExpiry),
	})
	if err != nil {
		return fmt.Errorf("store set-password token: %w", err)
	}
	msg := domain.SetPasswordEmail(u.Username, s.cfg.FrontendURL+domain.SetPasswordPath+raw)
	return s.mailer.Send(ctx, u.Email, msg.Subject, msg.HTML)
}

// Update overwrites a user's profile and role. The user is looked up before
// the role, as in Java, so an unknown user wins over an unknown role.
func (s *Service) Update(ctx context.Context, id int, in domain.UserInput) (domain.User, error) {
	if err := in.Validate(); err != nil {
		return domain.User{}, err
	}
	var u domain.User
	err := s.tx.WithinTx(ctx, func(ctx context.Context) error {
		var err error
		if u, err = s.users.UserByID(ctx, id); err != nil {
			return notFound(err, "User", id)
		}
		role, err := s.roles.RoleByID(ctx, *in.RoleID)
		if err != nil {
			return notFound(err, "Role", *in.RoleID)
		}
		u.Username, u.Email, u.PhoneNumber, u.RA, u.Role = in.Username, in.Email, in.PhoneNumber, in.RA, role
		return s.users.UpdateUser(ctx, u)
	})
	if err != nil {
		return domain.User{}, err
	}
	return u, nil
}

// Delete removes a user (their notices, documents, tokens, subscriptions and
// presences cascade). Deleting yourself is forbidden; a user who is still a
// document recipient yields domain.ErrConflict.
func (s *Service) Delete(ctx context.Context, id, requesterID int) error {
	if id == requesterID {
		return &domain.ForbiddenError{Message: domain.SelfDeleteMessage}
	}
	return notFound(s.users.DeleteUser(ctx, id), "User", id)
}

func notFound(err error, resource string, id int) error {
	if errors.Is(err, domain.ErrNotFound) {
		return &domain.NotFoundError{Resource: resource, ID: id}
	}
	return err
}

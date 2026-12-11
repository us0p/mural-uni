// Package auth implements login, session refresh, logout and the password
// (re)set flow (legacy AuthService).
package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"mural-uni.local/college-api-go/internal/domain"
)

// Users reads and updates users. Lookups return domain.ErrNotFound.
type Users interface {
	UserByUsername(ctx context.Context, username string) (domain.User, error)
	UserByEmail(ctx context.Context, email string) (domain.User, error)
	UserByID(ctx context.Context, id int) (domain.User, error)
	// SetFirstLoginAt sets first_login_at only while it is still NULL.
	SetFirstLoginAt(ctx context.Context, userID int, at time.Time) error
	IncrementTokenVersion(ctx context.Context, userID int) error
	UpdatePasswordHash(ctx context.Context, userID int, hash string) error
}

// ResetTokens persists password_reset_tokens.
type ResetTokens interface {
	// ResetTokenByHash returns the token (locked for update inside a
	// transaction) or domain.ErrNotFound.
	ResetTokenByHash(ctx context.Context, hash string) (domain.PasswordResetToken, error)
	MarkResetTokenUsed(ctx context.Context, id int, at time.Time) error
	// InvalidateUnusedResetTokens marks every unused token of the user as used at `at`.
	InvalidateUnusedResetTokens(ctx context.Context, userID int, at time.Time) error
	CreateResetToken(ctx context.Context, t domain.PasswordResetToken) error
}

// TokenIssuer signs session tokens.
type TokenIssuer interface {
	Issue(c domain.Credentials) (string, error)
}

// PasswordHasher hashes and checks passwords (bcrypt).
type PasswordHasher interface {
	Hash(password string) (string, error)
	Matches(password, hash string) bool
}

// Mailer sends one HTML email.
type Mailer interface {
	Send(ctx context.Context, to, subject, html string) error
}

// TxRunner runs fn in one database transaction.
type TxRunner interface {
	WithinTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// Config holds the settings the flows need.
type Config struct {
	FrontendURL      string
	ResetTokenExpiry time.Duration
}

// Service implements the auth use cases.
type Service struct {
	users  Users
	resets ResetTokens
	tokens TokenIssuer
	hasher PasswordHasher
	mailer Mailer
	tx     TxRunner
	cfg    Config

	now      func() time.Time
	rawToken func() (string, error)
}

// NewService returns a Service.
func NewService(users Users, resets ResetTokens, tokens TokenIssuer, hasher PasswordHasher,
	mailer Mailer, tx TxRunner, cfg Config,
) *Service {
	return &Service{
		users: users, resets: resets, tokens: tokens, hasher: hasher, mailer: mailer, tx: tx, cfg: cfg,
		now: time.Now, rawToken: domain.NewRawResetToken,
	}
}

// WithClock replaces time.Now (tests).
func (s *Service) WithClock(now func() time.Time) *Service { s.now = now; return s }

// WithTokenSource replaces the random reset-token generator (tests).
func (s *Service) WithTokenSource(f func() (string, error)) *Service { s.rawToken = f; return s }

// Session is a signed token plus the user it was issued for.
type Session struct {
	Token string
	User  domain.User
}

// Login checks the credentials, records the first login (read by the aluno
// portal's daysOnPlatform) and issues a token carrying the current
// token_version. It returns domain.ErrInvalidCredentials for an unknown user,
// a user without a password, or a wrong password.
func (s *Service) Login(ctx context.Context, username, password string) (Session, error) {
	if err := domain.ValidateLogin(username, password); err != nil {
		return Session{}, err
	}
	user, err := s.users.UserByUsername(ctx, username)
	if errors.Is(err, domain.ErrNotFound) {
		return Session{}, domain.ErrInvalidCredentials
	}
	if err != nil {
		return Session{}, err
	}
	if user.PasswordHash == nil || !s.hasher.Matches(password, *user.PasswordHash) {
		return Session{}, domain.ErrInvalidCredentials
	}
	if user.FirstLoginAt == nil {
		if err := s.users.SetFirstLoginAt(ctx, user.ID, s.now()); err != nil {
			return Session{}, err
		}
	}
	token, err := s.tokens.Issue(domain.Credentials{Principal: user.Principal(), TokenVersion: user.TokenVersion})
	if err != nil {
		return Session{}, err
	}
	return Session{Token: token, User: user}, nil
}

// Refresh reloads the caller and issues a fresh token (sliding session, GET
// /api/auth/me). As in Java, the token subject is the caller's current token
// subject while role and token_version come from the database.
func (s *Service) Refresh(ctx context.Context, p domain.Principal) (Session, error) {
	user, err := s.users.UserByID(ctx, p.UserID)
	if errors.Is(err, domain.ErrNotFound) {
		return Session{}, &domain.NotFoundError{Resource: "User", ID: p.UserID}
	}
	if err != nil {
		return Session{}, err
	}
	token, err := s.tokens.Issue(domain.Credentials{
		Principal:    domain.Principal{Username: p.Username, UserID: p.UserID, Role: user.Role.Name},
		TokenVersion: user.TokenVersion,
	})
	if err != nil {
		return Session{}, err
	}
	return Session{Token: token, User: user}, nil
}

// Logout revokes every token of the caller by bumping token_version. A nil
// principal (anonymous logout) does nothing.
func (s *Service) Logout(ctx context.Context, p *domain.Principal) error {
	if p == nil {
		return nil
	}
	return s.users.IncrementTokenVersion(ctx, p.UserID)
}

// SetPassword consumes a one-time token: it stores the new password, revokes
// existing sessions and marks the token used. Unknown, used or expired tokens
// yield domain.ErrInvalidResetToken.
func (s *Service) SetPassword(ctx context.Context, rawToken, password string) error {
	if err := domain.ValidateSetPassword(rawToken, password); err != nil {
		return err
	}
	return s.tx.WithinTx(ctx, func(ctx context.Context) error {
		t, err := s.resets.ResetTokenByHash(ctx, domain.HashResetToken(rawToken))
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ErrInvalidResetToken
		}
		if err != nil {
			return err
		}
		now := s.now()
		if !t.Usable(now) {
			return domain.ErrInvalidResetToken
		}
		hash, err := s.hasher.Hash(password)
		if err != nil {
			return err
		}
		if err := s.users.UpdatePasswordHash(ctx, t.UserID, hash); err != nil {
			return err
		}
		if err := s.users.IncrementTokenVersion(ctx, t.UserID); err != nil {
			return err
		}
		return s.resets.MarkResetTokenUsed(ctx, t.ID, now)
	})
}

// RequestPasswordReset emails a reset link when the address belongs to a
// user. It never reveals whether the address exists: unknown addresses and
// any failure after the lookup are logged and reported as success. Earlier
// unused tokens are invalidated; the email is sent after the commit.
func (s *Service) RequestPasswordReset(ctx context.Context, email string) error {
	if err := domain.ValidateForgotPassword(email); err != nil {
		return err
	}
	user, err := s.users.UserByEmail(ctx, email)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := s.issueResetEmail(ctx, user, email); err != nil {
		slog.WarnContext(ctx, "failed to send password-reset email", "userId", user.ID, "err", err)
	}
	return nil
}

func (s *Service) issueResetEmail(ctx context.Context, user domain.User, email string) error {
	raw, err := s.rawToken()
	if err != nil {
		return err
	}
	err = s.tx.WithinTx(ctx, func(ctx context.Context) error {
		now := s.now()
		if err := s.resets.InvalidateUnusedResetTokens(ctx, user.ID, now); err != nil {
			return err
		}
		return s.resets.CreateResetToken(ctx, domain.PasswordResetToken{
			UserID:    user.ID,
			TokenHash: domain.HashResetToken(raw),
			ExpiresAt: now.Add(s.cfg.ResetTokenExpiry),
		})
	})
	if err != nil {
		return fmt.Errorf("store reset token: %w", err)
	}
	msg := domain.PasswordResetEmail(user.Username, s.cfg.FrontendURL+domain.ResetPasswordPath+raw)
	return s.mailer.Send(ctx, email, msg.Subject, msg.HTML)
}

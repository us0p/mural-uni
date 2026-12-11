package identitydb

import (
	"context"
	"time"

	"mural-uni.local/college-api-go/internal/adapter/postgres"
	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/auth"
	"mural-uni.local/college-api-go/internal/usecase/user"
)

var (
	_ auth.ResetTokens = (*ResetTokenRepository)(nil)
	_ user.ResetTokens = (*ResetTokenRepository)(nil)
)

// ResetTokenRepository persists password_reset_tokens (hashes only).
type ResetTokenRepository struct{ db postgres.DB }

// NewResetTokenRepository returns a ResetTokenRepository.
func NewResetTokenRepository(db postgres.DB) *ResetTokenRepository {
	return &ResetTokenRepository{db: db}
}

// ResetTokenByHash returns the token with that SHA-256 hex hash, locking the
// row when called inside a transaction so concurrent uses serialize.
func (r *ResetTokenRepository) ResetTokenByHash(ctx context.Context, hash string) (domain.PasswordResetToken, error) {
	var t domain.PasswordResetToken
	err := postgres.Conn(ctx, r.db).QueryRow(ctx, `
		SELECT id, user_id, token, expires_at, used_at
		FROM password_reset_tokens WHERE token = $1 FOR UPDATE`, hash).
		Scan(&t.ID, &t.UserID, &t.TokenHash, &t.ExpiresAt, &t.UsedAt)
	return t, postgres.Classify(err)
}

// MarkResetTokenUsed sets used_at.
func (r *ResetTokenRepository) MarkResetTokenUsed(ctx context.Context, id int, at time.Time) error {
	_, err := postgres.Conn(ctx, r.db).Exec(ctx,
		`UPDATE password_reset_tokens SET used_at = $2 WHERE id = $1`, id, at)
	return err
}

// InvalidateUnusedResetTokens marks every unused token of the user as used.
func (r *ResetTokenRepository) InvalidateUnusedResetTokens(ctx context.Context, userID int, at time.Time) error {
	_, err := postgres.Conn(ctx, r.db).Exec(ctx,
		`UPDATE password_reset_tokens SET used_at = $2 WHERE user_id = $1 AND used_at IS NULL`, userID, at)
	return err
}

// CreateResetToken inserts a token.
func (r *ResetTokenRepository) CreateResetToken(ctx context.Context, t domain.PasswordResetToken) error {
	_, err := postgres.Conn(ctx, r.db).Exec(ctx, `
		INSERT INTO password_reset_tokens (user_id, token, expires_at, used_at)
		VALUES ($1, $2, $3, $4)`, t.UserID, t.TokenHash, t.ExpiresAt, t.UsedAt)
	return postgres.Classify(err)
}

// Package noticedb implements the notice-module ports (categories, notices,
// subscriptions, presences, stats) on PostgreSQL.
package noticedb

import (
	"context"
	"errors"
	"time"

	"mural-uni.local/college-api-go/internal/adapter/postgres"

	"github.com/jackc/pgx/v5"

	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/aluno"
	"mural-uni.local/college-api-go/internal/usecase/category"
	"mural-uni.local/college-api-go/internal/usecase/notice"
	"mural-uni.local/college-api-go/internal/usecase/stats"
)

var (
	_ category.Repository = (*CategoryRepository)(nil)
	_ notice.Categories   = (*CategoryRepository)(nil)
	_ aluno.Categories    = (*CategoryRepository)(nil)
	_ stats.Repository    = (*StatsRepository)(nil)
)

// CategoryRepository persists notice_category.
type CategoryRepository struct{ db postgres.DB }

// NewCategoryRepository returns a CategoryRepository.
func NewCategoryRepository(db postgres.DB) *CategoryRepository { return &CategoryRepository{db: db} }

// ListCategories returns all categories ordered by id.
func (r *CategoryRepository) ListCategories(ctx context.Context) ([]domain.NoticeCategory, error) {
	rows, err := postgres.Conn(ctx, r.db).Query(ctx, `SELECT id, name FROM notice_category ORDER BY id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.NoticeCategory, error) {
		var c domain.NoticeCategory
		err := row.Scan(&c.ID, &c.Name)
		return c, err
	})
}

// GetCategory returns one category.
func (r *CategoryRepository) GetCategory(ctx context.Context, id int) (domain.NoticeCategory, error) {
	return r.one(ctx, `SELECT id, name FROM notice_category WHERE id = $1`, id)
}

// CreateCategory inserts a category.
func (r *CategoryRepository) CreateCategory(ctx context.Context, name string) (domain.NoticeCategory, error) {
	return r.one(ctx, `INSERT INTO notice_category (name) VALUES ($1) RETURNING id, name`, name)
}

// UpdateCategory renames a category.
func (r *CategoryRepository) UpdateCategory(ctx context.Context, id int, name string) (domain.NoticeCategory, error) {
	return r.one(ctx, `UPDATE notice_category SET name = $2 WHERE id = $1 RETURNING id, name`, id, name)
}

// DeleteCategory removes a category.
func (r *CategoryRepository) DeleteCategory(ctx context.Context, id int) error {
	tag, err := postgres.Conn(ctx, r.db).Exec(ctx, `DELETE FROM notice_category WHERE id = $1`, id)
	if err != nil {
		return postgres.Classify(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *CategoryRepository) one(ctx context.Context, sql string, args ...any) (domain.NoticeCategory, error) {
	var c domain.NoticeCategory
	err := postgres.Conn(ctx, r.db).QueryRow(ctx, sql, args...).Scan(&c.ID, &c.Name)
	return c, postgres.Classify(err)
}

// StatsRepository runs the landing-page aggregate queries.
type StatsRepository struct{ db postgres.DB }

// NewStatsRepository returns a StatsRepository.
func NewStatsRepository(db postgres.DB) *StatsRepository { return &StatsRepository{db: db} }

// CountActiveNoticesByCategorySince counts non-deleted notices of a category created at or after since.
func (r *StatsRepository) CountActiveNoticesByCategorySince(ctx context.Context, cat string, since time.Time) (int64, error) {
	return r.count(ctx, `
		SELECT COUNT(*) FROM notices n JOIN notice_category c ON c.id = n.category_id
		WHERE n.deleted_at IS NULL AND LOWER(c.name) = LOWER($1) AND n.created_at >= $2`, cat, since)
}

// CountActiveNoticesByCategory counts non-deleted notices of a category.
func (r *StatsRepository) CountActiveNoticesByCategory(ctx context.Context, cat string) (int64, error) {
	return r.count(ctx, `
		SELECT COUNT(*) FROM notices n JOIN notice_category c ON c.id = n.category_id
		WHERE n.deleted_at IS NULL AND LOWER(c.name) = LOWER($1)`, cat)
}

// CountUsersByRole counts users whose role name matches case-insensitively.
func (r *StatsRepository) CountUsersByRole(ctx context.Context, roleName string) (int64, error) {
	return r.count(ctx, `
		SELECT COUNT(*) FROM users u JOIN roles ro ON ro.id = u.role_id
		WHERE LOWER(ro.name) = LOWER($1)`, roleName)
}

// LatestActiveNoticeTitle returns the newest non-deleted notice title, or nil.
func (r *StatsRepository) LatestActiveNoticeTitle(ctx context.Context) (*string, error) {
	var title string
	err := r.db.QueryRow(ctx, `
		SELECT title FROM notices WHERE deleted_at IS NULL
		ORDER BY created_at DESC LIMIT 1`).Scan(&title)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil //nolint:nilnil // "no latest notice" is a valid, non-error result
	}
	if err != nil {
		return nil, err
	}
	return &title, nil
}

func (r *StatsRepository) count(ctx context.Context, sql string, args ...any) (int64, error) {
	var n int64
	err := r.db.QueryRow(ctx, sql, args...).Scan(&n)
	return n, err
}

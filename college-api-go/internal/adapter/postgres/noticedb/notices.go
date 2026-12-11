package noticedb

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"mural-uni.local/college-api-go/internal/adapter/postgres"
	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/aluno"
	"mural-uni.local/college-api-go/internal/usecase/notice"
)

var (
	_ notice.Repository   = (*NoticeRepository)(nil)
	_ aluno.Notices       = (*NoticeRepository)(nil)
	_ notice.Users        = (*UserReader)(nil)
	_ aluno.Users         = (*UserReader)(nil)
	_ notice.Subscribers  = (*SubscriptionRepository)(nil)
	_ aluno.Subscriptions = (*SubscriptionRepository)(nil)
	_ aluno.Presences     = (*PresenceRepository)(nil)
)

// noticeColumns selects a domain.Notice from notices n joined with users u
// and notice_category c (see scanNotice).
const noticeColumns = `
	n.id, n.user_id, u.username, n.title, n.markdown_content, n.cover_img_url,
	c.id, c.name, n.created_at, n.updated_at, n.deleted_at`

const noticeFrom = `
	FROM notices n` + noticeJoins

// changedFrom reads the row returned by a data-modifying CTE named "changed"
// (the statement's snapshot does not see it in the notices table yet).
const changedFrom = `
	FROM changed n` + noticeJoins

const noticeJoins = `
	JOIN users u ON u.id = n.user_id
	JOIN notice_category c ON c.id = n.category_id`

func scanNotice(row pgx.Row, extra ...any) (domain.Notice, error) {
	var n domain.Notice
	dest := append([]any{
		&n.ID, &n.UserID, &n.Username, &n.Title, &n.MarkdownContent, &n.CoverImgURL,
		&n.Category.ID, &n.Category.Name, &n.CreatedAt, &n.UpdatedAt, &n.DeletedAt,
	}, extra...)
	err := row.Scan(dest...)
	return n, err
}

// NoticeRepository persists notices.
type NoticeRepository struct{ db postgres.DB }

// NewNoticeRepository returns a NoticeRepository.
func NewNoticeRepository(db postgres.DB) *NoticeRepository { return &NoticeRepository{db: db} }

// searchFilter matches the legacy Specification: ILIKE '%term%' over the
// title, category name and author username. The term is not escaped, so
// '%' and '_' act as wildcards exactly as in the Java app.
const searchFilter = `
	AND ($1::text = '' OR n.title ILIKE '%' || $1 || '%'
	     OR c.name ILIKE '%' || $1 || '%'
	     OR u.username ILIKE '%' || $1 || '%')`

// ListActiveNotices returns non-deleted notices newest first (id breaks ties
// so pages are stable) and the total number of matches.
func (r *NoticeRepository) ListActiveNotices(ctx context.Context, search string, offset int64, limit int) ([]domain.Notice, int64, error) {
	db := postgres.Conn(ctx, r.db)
	var total int64
	if err := db.QueryRow(ctx, `SELECT COUNT(*)`+noticeFrom+`
		WHERE n.deleted_at IS NULL`+searchFilter, search).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := db.Query(ctx, `SELECT`+noticeColumns+noticeFrom+`
		WHERE n.deleted_at IS NULL`+searchFilter+`
		ORDER BY n.created_at DESC, n.id DESC
		OFFSET $2 LIMIT $3`, search, offset, limit)
	if err != nil {
		return nil, 0, err
	}
	notices, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Notice, error) {
		return scanNotice(row)
	})
	if err != nil {
		return nil, 0, err
	}
	return notices, total, nil
}

// GetNotice returns a notice by id, soft-deleted included.
func (r *NoticeRepository) GetNotice(ctx context.Context, id int) (domain.Notice, error) {
	n, err := scanNotice(postgres.Conn(ctx, r.db).QueryRow(ctx, `SELECT`+noticeColumns+noticeFrom+` WHERE n.id = $1`, id))
	return n, postgres.Classify(err)
}

// CreateNotice inserts a notice with created_at = updated_at.
func (r *NoticeRepository) CreateNotice(ctx context.Context, in notice.NewNotice) (domain.Notice, error) {
	n, err := scanNotice(postgres.Conn(ctx, r.db).QueryRow(ctx, `
		WITH changed AS (
			INSERT INTO notices (user_id, title, markdown_content, cover_img_url, category_id, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $6)
			RETURNING *
		)
		SELECT`+noticeColumns+changedFrom,
		in.UserID, in.Title, in.MarkdownContent, in.CoverImgURL, in.CategoryID, in.CreatedAt))
	return n, postgres.Classify(err)
}

// UpdateNotice overwrites the editable fields and updated_at.
func (r *NoticeRepository) UpdateNotice(ctx context.Context, id int, c notice.Changes) (domain.Notice, error) {
	n, err := scanNotice(postgres.Conn(ctx, r.db).QueryRow(ctx, `
		WITH changed AS (
			UPDATE notices SET title = $2, markdown_content = $3, cover_img_url = $4,
				category_id = $5, updated_at = $6
			WHERE id = $1
			RETURNING *
		)
		SELECT`+noticeColumns+changedFrom,
		id, c.Title, c.MarkdownContent, c.CoverImgURL, c.CategoryID, c.UpdatedAt))
	return n, postgres.Classify(err)
}

// SoftDeleteNotice sets deleted_at (again, if already deleted).
func (r *NoticeRepository) SoftDeleteNotice(ctx context.Context, id int, at time.Time) error {
	tag, err := postgres.Conn(ctx, r.db).Exec(ctx, `UPDATE notices SET deleted_at = $2 WHERE id = $1`, id, at)
	if err != nil {
		return postgres.Classify(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// UserReader reads the users table (owned by the identity module).
type UserReader struct{ db postgres.DB }

// NewUserReader returns a UserReader.
func NewUserReader(db postgres.DB) *UserReader { return &UserReader{db: db} }

// UserExists reports whether a user id exists.
func (r *UserReader) UserExists(ctx context.Context, id int) (bool, error) {
	var ok bool
	err := postgres.Conn(ctx, r.db).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1)`, id).Scan(&ok)
	return ok, err
}

// FirstLoginAt returns users.first_login_at, or domain.ErrNotFound.
func (r *UserReader) FirstLoginAt(ctx context.Context, id int) (*time.Time, error) {
	var at *time.Time
	err := postgres.Conn(ctx, r.db).QueryRow(ctx, `SELECT first_login_at FROM users WHERE id = $1`, id).Scan(&at)
	if err != nil {
		return nil, postgres.Classify(err)
	}
	return at, nil
}

// SubscriptionRepository persists notice_subscriptions.
type SubscriptionRepository struct{ db postgres.DB }

// NewSubscriptionRepository returns a SubscriptionRepository.
func NewSubscriptionRepository(db postgres.DB) *SubscriptionRepository {
	return &SubscriptionRepository{db: db}
}

// ListSubscribedCategories returns the user's categories in subscription order.
func (r *SubscriptionRepository) ListSubscribedCategories(ctx context.Context, userID int) ([]domain.NoticeCategory, error) {
	rows, err := postgres.Conn(ctx, r.db).Query(ctx, `
		SELECT c.id, c.name FROM notice_subscriptions s
		JOIN notice_category c ON c.id = s.category_id
		WHERE s.user_id = $1 ORDER BY s.id`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.NoticeCategory, error) {
		var c domain.NoticeCategory
		err := row.Scan(&c.ID, &c.Name)
		return c, err
	})
}

// DeleteSubscriptions removes every subscription of the user.
func (r *SubscriptionRepository) DeleteSubscriptions(ctx context.Context, userID int) error {
	_, err := postgres.Conn(ctx, r.db).Exec(ctx, `DELETE FROM notice_subscriptions WHERE user_id = $1`, userID)
	return err
}

// AddSubscription inserts one subscription (ErrConflict when duplicated).
func (r *SubscriptionRepository) AddSubscription(ctx context.Context, userID, categoryID int) error {
	_, err := postgres.Conn(ctx, r.db).Exec(ctx,
		`INSERT INTO notice_subscriptions (user_id, category_id) VALUES ($1, $2)`, userID, categoryID)
	return postgres.Classify(err)
}

// ListSubscribers returns email and username of the category's subscribers.
func (r *SubscriptionRepository) ListSubscribers(ctx context.Context, categoryID int) ([]domain.Subscriber, error) {
	rows, err := postgres.Conn(ctx, r.db).Query(ctx, `
		SELECT u.email, u.username FROM notice_subscriptions s
		JOIN users u ON u.id = s.user_id
		WHERE s.category_id = $1 ORDER BY s.id`, categoryID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Subscriber, error) {
		var s domain.Subscriber
		err := row.Scan(&s.Email, &s.Username)
		return s, err
	})
}

// PresenceRepository persists event_presences.
type PresenceRepository struct{ db postgres.DB }

// NewPresenceRepository returns a PresenceRepository.
func NewPresenceRepository(db postgres.DB) *PresenceRepository { return &PresenceRepository{db: db} }

// ListEventNotices returns the active notices of the category (compared
// case-insensitively), newest first, each flagged with the user's presence.
func (r *PresenceRepository) ListEventNotices(ctx context.Context, userID int, category string) ([]domain.NoticeWithPresence, error) {
	rows, err := postgres.Conn(ctx, r.db).Query(ctx, `SELECT`+noticeColumns+`,
		EXISTS (SELECT 1 FROM event_presences p WHERE p.notice_id = n.id AND p.user_id = $1)`+noticeFrom+`
		WHERE n.deleted_at IS NULL AND LOWER(c.name) = LOWER($2)
		ORDER BY n.created_at DESC, n.id DESC`, userID, category)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.NoticeWithPresence, error) {
		var out domain.NoticeWithPresence
		var err error
		out.Notice, err = scanNotice(row, &out.Attended)
		return out, err
	})
}

// HasPresence reports whether the user marked presence on the notice.
func (r *PresenceRepository) HasPresence(ctx context.Context, userID, noticeID int) (bool, error) {
	var ok bool
	err := postgres.Conn(ctx, r.db).QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM event_presences WHERE user_id = $1 AND notice_id = $2)`,
		userID, noticeID).Scan(&ok)
	return ok, err
}

// AddPresence records a presence; an existing one is kept unchanged.
func (r *PresenceRepository) AddPresence(ctx context.Context, userID, noticeID int, at time.Time) error {
	_, err := postgres.Conn(ctx, r.db).Exec(ctx, `
		INSERT INTO event_presences (user_id, notice_id, marked_at) VALUES ($1, $2, $3)
		ON CONFLICT (user_id, notice_id) DO NOTHING`, userID, noticeID, at)
	return postgres.Classify(err)
}

// RemovePresence deletes the user's presence on the notice, if any.
func (r *PresenceRepository) RemovePresence(ctx context.Context, userID, noticeID int) error {
	_, err := postgres.Conn(ctx, r.db).Exec(ctx,
		`DELETE FROM event_presences WHERE user_id = $1 AND notice_id = $2`, userID, noticeID)
	return err
}

// CountPresences counts the user's presences (soft-deleted notices included,
// as in the legacy query).
func (r *PresenceRepository) CountPresences(ctx context.Context, userID int) (int64, error) {
	var n int64
	err := postgres.Conn(ctx, r.db).QueryRow(ctx, `SELECT COUNT(*) FROM event_presences WHERE user_id = $1`, userID).Scan(&n)
	return n, err
}

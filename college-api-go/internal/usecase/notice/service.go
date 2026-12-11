// Package notice implements the notice use cases: paged search, read,
// create (with subscriber notifications), update and soft delete.
package notice

import (
	"context"
	"errors"
	"strings"
	"time"

	"mural-uni.local/college-api-go/internal/domain"
)

// Resource names used in not-found messages (legacy wording).
const (
	resourceNotice   = "Notice"
	resourceUser     = "User"
	resourceCategory = "NoticeCategory"
)

// NewNotice is what Repository.CreateNotice inserts.
type NewNotice struct {
	CreatedAt       time.Time
	CoverImgURL     *string
	Title           string
	MarkdownContent string
	UserID          int
	CategoryID      int
}

// Changes is what Repository.UpdateNotice writes.
type Changes struct {
	UpdatedAt       time.Time
	CoverImgURL     *string
	Title           string
	MarkdownContent string
	CategoryID      int
}

// Repository persists notices. Lookups by id include soft-deleted notices
// and return domain.ErrNotFound for unknown ids.
type Repository interface {
	// ListActiveNotices returns non-deleted notices, newest first, matching
	// search (ILIKE over title, category name and author username; "" means
	// no filter), plus the total number of matches.
	ListActiveNotices(ctx context.Context, search string, offset int64, limit int) ([]domain.Notice, int64, error)
	GetNotice(ctx context.Context, id int) (domain.Notice, error)
	CreateNotice(ctx context.Context, n NewNotice) (domain.Notice, error)
	UpdateNotice(ctx context.Context, id int, c Changes) (domain.Notice, error)
	SoftDeleteNotice(ctx context.Context, id int, at time.Time) error
}

// Categories looks up notice categories (domain.ErrNotFound when missing).
type Categories interface {
	GetCategory(ctx context.Context, id int) (domain.NoticeCategory, error)
}

// Users checks that a user exists.
type Users interface {
	UserExists(ctx context.Context, id int) (bool, error)
}

// TxRunner runs fn in one database transaction (satisfied by
// postgres.TxManager).
type TxRunner interface {
	WithinTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// Notifier is told about every committed notice. It must not block or fail
// the request (see MailNotifier).
type Notifier interface {
	NoticeCreated(n domain.Notice)
}

// Clock abstracts time for deterministic tests.
type Clock func() time.Time

// Deps are the Service collaborators.
type Deps struct {
	Notices    Repository
	Categories Categories
	Users      Users
	Tx         TxRunner
	Notifier   Notifier
	Now        Clock // nil means time.Now
}

// Service implements the notice use cases.
type Service struct {
	notices    Repository
	categories Categories
	users      Users
	tx         TxRunner
	notifier   Notifier
	now        Clock
}

// NewService returns a Service.
func NewService(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Service{
		notices: d.Notices, categories: d.Categories, users: d.Users,
		tx: d.Tx, notifier: d.Notifier, now: d.Now,
	}
}

// List returns one page of active notices. page >= 0 and size >= 1 are the
// caller's responsibility (the handler rejects other values).
func (s *Service) List(ctx context.Context, search string, page, size int) (domain.NoticePage, error) {
	if strings.TrimSpace(search) == "" {
		search = ""
	}
	content, total, err := s.notices.ListActiveNotices(ctx, search, int64(page)*int64(size), size)
	if err != nil {
		return domain.NoticePage{}, err
	}
	return domain.NewNoticePage(content, page, size, total), nil
}

// Get returns a notice, including a soft-deleted one.
func (s *Service) Get(ctx context.Context, id int) (domain.Notice, error) {
	n, err := s.notices.GetNotice(ctx, id)
	return n, notFound(err, resourceNotice, id)
}

// Create publishes a notice authored by actor and, once committed, hands it
// to the notifier (subscriber emails are sent in the background).
func (s *Service) Create(ctx context.Context, actor domain.Principal, d domain.NoticeDraft) (domain.Notice, error) {
	if !domain.CanAuthorNotices(actor.Role) {
		return domain.Notice{}, domain.ErrForbidden
	}
	if err := d.Validate(); err != nil {
		return domain.Notice{}, err
	}
	var created domain.Notice
	err := s.tx.WithinTx(ctx, func(ctx context.Context) error {
		if err := s.requireUser(ctx, actor.UserID); err != nil {
			return err
		}
		if err := s.requireCategory(ctx, *d.CategoryID); err != nil {
			return err
		}
		var err error
		created, err = s.notices.CreateNotice(ctx, NewNotice{
			UserID: actor.UserID, Title: d.Title, MarkdownContent: d.MarkdownContent,
			CoverImgURL: d.CoverImgURL, CategoryID: *d.CategoryID, CreatedAt: s.now(),
		})
		return err
	})
	if err != nil {
		return domain.Notice{}, err
	}
	s.notifier.NoticeCreated(created)
	return created, nil
}

// Update replaces a notice's content and category. Soft-deleted notices can
// still be updated (legacy behavior).
func (s *Service) Update(ctx context.Context, actor domain.Principal, id int, d domain.NoticeDraft) (domain.Notice, error) {
	if !domain.CanAuthorNotices(actor.Role) {
		return domain.Notice{}, domain.ErrForbidden
	}
	if err := d.Validate(); err != nil {
		return domain.Notice{}, err
	}
	var updated domain.Notice
	err := s.tx.WithinTx(ctx, func(ctx context.Context) error {
		if _, err := s.Get(ctx, id); err != nil {
			return err
		}
		if err := s.requireCategory(ctx, *d.CategoryID); err != nil {
			return err
		}
		var err error
		updated, err = s.notices.UpdateNotice(ctx, id, Changes{
			Title: d.Title, MarkdownContent: d.MarkdownContent, CoverImgURL: d.CoverImgURL,
			CategoryID: *d.CategoryID, UpdatedAt: s.now(),
		})
		return notFound(err, resourceNotice, id)
	})
	if err != nil {
		return domain.Notice{}, err
	}
	return updated, nil
}

// Delete soft-deletes a notice (deleting it again refreshes deleted_at).
func (s *Service) Delete(ctx context.Context, actor domain.Principal, id int) error {
	if !domain.CanAuthorNotices(actor.Role) {
		return domain.ErrForbidden
	}
	return notFound(s.notices.SoftDeleteNotice(ctx, id, s.now()), resourceNotice, id)
}

func (s *Service) requireUser(ctx context.Context, id int) error {
	ok, err := s.users.UserExists(ctx, id)
	if err != nil {
		return err
	}
	if !ok {
		return &domain.NotFoundError{Resource: resourceUser, ID: id}
	}
	return nil
}

func (s *Service) requireCategory(ctx context.Context, id int) error {
	_, err := s.categories.GetCategory(ctx, id)
	return notFound(err, resourceCategory, id)
}

// notFound gives a bare domain.ErrNotFound the legacy "<Resource> not found
// with id: <id>" message.
func notFound(err error, resource string, id int) error {
	var nf *domain.NotFoundError
	if errors.Is(err, domain.ErrNotFound) && !errors.As(err, &nf) {
		return &domain.NotFoundError{Resource: resource, ID: id}
	}
	return err
}

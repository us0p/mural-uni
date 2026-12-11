// Package aluno implements the student portal: dashboard, category
// subscriptions and event presences.
package aluno

import (
	"context"
	"errors"
	"time"

	"mural-uni.local/college-api-go/internal/domain"
)

// Resource names used in not-found messages (legacy wording).
const (
	resourceNotice   = "Notice"
	resourceUser     = "User"
	resourceCategory = "NoticeCategory"
)

// Subscriptions persists notice_subscriptions. AddSubscription returns
// domain.ErrConflict for a duplicate (user, category) pair.
type Subscriptions interface {
	ListSubscribedCategories(ctx context.Context, userID int) ([]domain.NoticeCategory, error)
	DeleteSubscriptions(ctx context.Context, userID int) error
	AddSubscription(ctx context.Context, userID, categoryID int) error
}

// Presences persists event_presences.
type Presences interface {
	// ListEventNotices returns the active notices of the named category
	// (case-insensitive), newest first, flagged with the user's presence.
	ListEventNotices(ctx context.Context, userID int, category string) ([]domain.NoticeWithPresence, error)
	HasPresence(ctx context.Context, userID, noticeID int) (bool, error)
	// AddPresence is idempotent.
	AddPresence(ctx context.Context, userID, noticeID int, at time.Time) error
	RemovePresence(ctx context.Context, userID, noticeID int) error
	CountPresences(ctx context.Context, userID int) (int64, error)
}

// Notices reads a notice by id, soft-deleted included (domain.ErrNotFound).
type Notices interface {
	GetNotice(ctx context.Context, id int) (domain.Notice, error)
}

// Categories looks up categories (domain.ErrNotFound when missing).
type Categories interface {
	GetCategory(ctx context.Context, id int) (domain.NoticeCategory, error)
}

// Users reads the user facts the portal needs.
type Users interface {
	UserExists(ctx context.Context, id int) (bool, error)
	// FirstLoginAt returns users.first_login_at (nil if never set) or
	// domain.ErrNotFound for an unknown user.
	FirstLoginAt(ctx context.Context, id int) (*time.Time, error)
}

// TxRunner runs fn in one database transaction.
type TxRunner interface {
	WithinTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// Clock abstracts time for deterministic tests.
type Clock func() time.Time

// Deps are the Service collaborators.
type Deps struct {
	Subscriptions Subscriptions
	Presences     Presences
	Notices       Notices
	Categories    Categories
	Users         Users
	Tx            TxRunner
	Now           Clock // nil means time.Now
}

// Service implements the aluno use cases. userID is always the caller's.
type Service struct{ d Deps }

// NewService returns a Service.
func NewService(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Service{d: d}
}

// Subscriptions returns the categories the user is subscribed to (never nil).
func (s *Service) Subscriptions(ctx context.Context, userID int) ([]domain.NoticeCategory, error) {
	cats, err := s.d.Subscriptions.ListSubscribedCategories(ctx, userID)
	if err != nil {
		return nil, err
	}
	if cats == nil {
		cats = []domain.NoticeCategory{}
	}
	return cats, nil
}

// SetSubscriptions replaces all of the user's subscriptions in one
// transaction; any unknown category rolls everything back.
func (s *Service) SetSubscriptions(ctx context.Context, userID int, categoryIDs []int) error {
	return s.d.Tx.WithinTx(ctx, func(ctx context.Context) error {
		if err := s.d.Subscriptions.DeleteSubscriptions(ctx, userID); err != nil {
			return err
		}
		for _, categoryID := range categoryIDs {
			if _, err := s.d.Categories.GetCategory(ctx, categoryID); err != nil {
				return notFound(err, resourceCategory, categoryID)
			}
			if err := s.requireUser(ctx, userID); err != nil {
				return err
			}
			if err := s.d.Subscriptions.AddSubscription(ctx, userID, categoryID); err != nil {
				return err
			}
		}
		return nil
	})
}

// Presences lists the active "evento" notices with the user's attendance.
func (s *Service) Presences(ctx context.Context, userID int) ([]domain.NoticeWithPresence, error) {
	out, err := s.d.Presences.ListEventNotices(ctx, userID, domain.CategoryEvento)
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []domain.NoticeWithPresence{}
	}
	return out, nil
}

// MarkPresence records attendance at an "evento" notice; marking twice is a
// no-op.
func (s *Service) MarkPresence(ctx context.Context, userID, noticeID int) error {
	return s.d.Tx.WithinTx(ctx, func(ctx context.Context) error {
		n, err := s.d.Notices.GetNotice(ctx, noticeID)
		if err != nil {
			return notFound(err, resourceNotice, noticeID)
		}
		if !n.IsEvent() {
			return domain.ErrPresenceNotEvent
		}
		marked, err := s.d.Presences.HasPresence(ctx, userID, noticeID)
		if err != nil || marked {
			return err
		}
		if err := s.requireUser(ctx, userID); err != nil {
			return err
		}
		return s.d.Presences.AddPresence(ctx, userID, noticeID, s.d.Now())
	})
}

// RemovePresence deletes the attendance record, if any.
func (s *Service) RemovePresence(ctx context.Context, userID, noticeID int) error {
	return s.d.Presences.RemovePresence(ctx, userID, noticeID)
}

// Dashboard returns the student's statistics.
func (s *Service) Dashboard(ctx context.Context, userID int) (domain.AlunoStats, error) {
	attended, err := s.d.Presences.CountPresences(ctx, userID)
	if err != nil {
		return domain.AlunoStats{}, err
	}
	first, err := s.d.Users.FirstLoginAt(ctx, userID)
	if err != nil {
		return domain.AlunoStats{}, notFound(err, resourceUser, userID)
	}
	return domain.AlunoStats{EventsAttended: attended, DaysOnPlatform: domain.DaysOnPlatform(first, s.d.Now())}, nil
}

func (s *Service) requireUser(ctx context.Context, id int) error {
	ok, err := s.d.Users.UserExists(ctx, id)
	if err != nil {
		return err
	}
	if !ok {
		return &domain.NotFoundError{Resource: resourceUser, ID: id}
	}
	return nil
}

func notFound(err error, resource string, id int) error {
	var nf *domain.NotFoundError
	if errors.Is(err, domain.ErrNotFound) && !errors.As(err, &nf) {
		return &domain.NotFoundError{Resource: resource, ID: id}
	}
	return err
}

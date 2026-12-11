// Package stats computes the public landing-page statistics.
package stats

import (
	"context"
	"time"

	"mural-uni.local/college-api-go/internal/domain"
)

// Repository provides the aggregate queries. Category and role names are
// compared case-insensitively; "active" means not soft-deleted.
type Repository interface {
	CountActiveNoticesByCategorySince(ctx context.Context, category string, since time.Time) (int64, error)
	CountActiveNoticesByCategory(ctx context.Context, category string) (int64, error)
	CountUsersByRole(ctx context.Context, role string) (int64, error)
	LatestActiveNoticeTitle(ctx context.Context) (*string, error)
}

// Clock abstracts time for deterministic tests.
type Clock func() time.Time

// Service implements the stats use case.
type Service struct {
	repo Repository
	now  Clock
}

// NewService returns a Service; a nil clock means time.Now.
func NewService(repo Repository, now Clock) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{repo: repo, now: now}
}

// semesterMonths is the "current semester" window for event counts.
const semesterMonths = 6

// Get computes the statistics.
func (s *Service) Get(ctx context.Context) (domain.Stats, error) {
	var (
		st  domain.Stats
		err error
	)
	since := MinusMonths(s.now(), semesterMonths)
	if st.SemesterEventCount, err = s.repo.CountActiveNoticesByCategorySince(ctx, domain.CategoryEvento, since); err != nil {
		return domain.Stats{}, err
	}
	if st.JobPostCount, err = s.repo.CountActiveNoticesByCategory(ctx, domain.CategoryEstagio); err != nil {
		return domain.Stats{}, err
	}
	if st.ConnectedStudents, err = s.repo.CountUsersByRole(ctx, domain.RoleAluno); err != nil {
		return domain.Stats{}, err
	}
	if st.LatestNews, err = s.repo.LatestActiveNoticeTitle(ctx); err != nil {
		return domain.Stats{}, err
	}
	return st, nil
}

// MinusMonths subtracts months the way java.time does: the day of month is
// clamped to the target month's length (Aug 31 - 6 months = Feb 28/29), where
// time.AddDate would normalize into March.
func MinusMonths(t time.Time, months int) time.Time {
	y, m, d := t.Date()
	first := time.Date(y, m-time.Month(months), 1, 0, 0, 0, 0, t.Location())
	lastDay := first.AddDate(0, 1, -1).Day()
	d = min(d, lastDay)
	return time.Date(first.Year(), first.Month(), d, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
}

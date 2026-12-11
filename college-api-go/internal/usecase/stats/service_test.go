package stats_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/stats"
)

type fakeRepo struct {
	events, jobs, students int64
	latest                 *string
	err                    error
	gotCategories          []string
	gotRole                string
	gotSince               time.Time
}

func (f *fakeRepo) CountActiveNoticesByCategorySince(_ context.Context, c string, since time.Time) (int64, error) {
	f.gotCategories = append(f.gotCategories, c)
	f.gotSince = since
	return f.events, f.err
}

func (f *fakeRepo) CountActiveNoticesByCategory(_ context.Context, c string) (int64, error) {
	f.gotCategories = append(f.gotCategories, c)
	return f.jobs, nil
}

func (f *fakeRepo) CountUsersByRole(_ context.Context, r string) (int64, error) {
	f.gotRole = r
	return f.students, nil
}

func (f *fakeRepo) LatestActiveNoticeTitle(context.Context) (*string, error) { return f.latest, nil }

func TestGetQueriesLegacyCategoriesAndSemesterWindow(t *testing.T) {
	title := "Semana acadêmica"
	repo := &fakeRepo{events: 4, jobs: 2, students: 30, latest: &title}
	now := time.Date(2026, 8, 31, 10, 0, 0, 0, time.UTC)

	st, err := stats.NewService(repo, func() time.Time { return now }).Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := domain.Stats{SemesterEventCount: 4, JobPostCount: 2, ConnectedStudents: 30, LatestNews: &title}
	if st.SemesterEventCount != want.SemesterEventCount || st.JobPostCount != want.JobPostCount ||
		st.ConnectedStudents != want.ConnectedStudents || *st.LatestNews != title {
		t.Fatalf("got %+v", st)
	}
	if strings.Join(repo.gotCategories, ",") != "evento,estágio" || repo.gotRole != domain.RoleAluno {
		t.Fatalf("queried %v / %s", repo.gotCategories, repo.gotRole)
	}
	if w := time.Date(2026, 2, 28, 10, 0, 0, 0, time.UTC); !repo.gotSince.Equal(w) {
		t.Fatalf("since = %v, want %v", repo.gotSince, w)
	}
}

func TestGetPropagatesErrors(t *testing.T) {
	boom := errors.New("db")
	if _, err := stats.NewService(&fakeRepo{err: boom}, nil).Get(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
}

func TestMinusMonthsMatchesJavaTime(t *testing.T) {
	cases := []struct{ in, want string }{
		{"2026-08-31", "2026-02-28"},
		{"2028-08-31", "2028-02-29"},
		{"2026-03-15", "2025-09-15"},
		{"2026-12-31", "2026-06-30"},
		{"2026-01-01", "2025-07-01"},
	}
	for _, c := range cases {
		in, _ := time.Parse(time.DateOnly, c.in)
		if got := stats.MinusMonths(in, 6).Format(time.DateOnly); got != c.want {
			t.Errorf("%s - 6 months = %s, want %s", c.in, got, c.want)
		}
	}
}

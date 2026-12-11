package aluno_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/aluno"
)

var now = time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)

// store is an in-memory database with snapshot/rollback for WithinTx.
type store struct {
	subs       map[int][]int // user → category ids, in insertion order
	presences  map[[2]int]time.Time
	notices    map[int]domain.Notice
	categories map[int]string
	users      map[int]*time.Time // id → first_login_at
	txCalls    int
	gotCat     string
}

func newStore() *store {
	firstLogin := now.Add(-(3*24*time.Hour + time.Hour))
	return &store{
		subs:       map[int][]int{},
		presences:  map[[2]int]time.Time{},
		categories: map[int]string{1: "geral", 2: "Evento", 3: "estágio"},
		notices: map[int]domain.Notice{
			10: {ID: 10, Category: domain.NoticeCategory{ID: 2, Name: "Evento"}},
			11: {ID: 11, Category: domain.NoticeCategory{ID: 1, Name: "geral"}},
		},
		users: map[int]*time.Time{7: &firstLogin, 8: nil},
	}
}

func (s *store) WithinTx(ctx context.Context, fn func(context.Context) error) error {
	s.txCalls++
	subs := map[int][]int{}
	for k, v := range s.subs {
		subs[k] = slices.Clone(v)
	}
	pres := map[[2]int]time.Time{}
	for k, v := range s.presences {
		pres[k] = v
	}
	if err := fn(ctx); err != nil {
		s.subs, s.presences = subs, pres
		return err
	}
	return nil
}

func (s *store) ListSubscribedCategories(_ context.Context, userID int) ([]domain.NoticeCategory, error) {
	var out []domain.NoticeCategory
	for _, id := range s.subs[userID] {
		out = append(out, domain.NoticeCategory{ID: id, Name: s.categories[id]})
	}
	return out, nil
}

func (s *store) DeleteSubscriptions(_ context.Context, userID int) error {
	delete(s.subs, userID)
	return nil
}

func (s *store) AddSubscription(_ context.Context, userID, categoryID int) error {
	if slices.Contains(s.subs[userID], categoryID) {
		return domain.ErrConflict
	}
	s.subs[userID] = append(s.subs[userID], categoryID)
	return nil
}

func (s *store) ListEventNotices(_ context.Context, userID int, category string) ([]domain.NoticeWithPresence, error) {
	s.gotCat = category
	var out []domain.NoticeWithPresence
	for id := range s.notices {
		n := s.notices[id]
		if n.IsEvent() && n.DeletedAt == nil {
			_, ok := s.presences[[2]int{userID, n.ID}]
			out = append(out, domain.NoticeWithPresence{Notice: n, Attended: ok})
		}
	}
	return out, nil
}

func (s *store) HasPresence(_ context.Context, userID, noticeID int) (bool, error) {
	_, ok := s.presences[[2]int{userID, noticeID}]
	return ok, nil
}

func (s *store) AddPresence(_ context.Context, userID, noticeID int, at time.Time) error {
	s.presences[[2]int{userID, noticeID}] = at
	return nil
}

func (s *store) RemovePresence(_ context.Context, userID, noticeID int) error {
	delete(s.presences, [2]int{userID, noticeID})
	return nil
}

func (s *store) CountPresences(_ context.Context, userID int) (int64, error) {
	var n int64
	for k := range s.presences {
		if k[0] == userID {
			n++
		}
	}
	return n, nil
}

func (s *store) GetNotice(_ context.Context, id int) (domain.Notice, error) {
	n, ok := s.notices[id]
	if !ok {
		return domain.Notice{}, domain.ErrNotFound
	}
	return n, nil
}

func (s *store) GetCategory(_ context.Context, id int) (domain.NoticeCategory, error) {
	name, ok := s.categories[id]
	if !ok {
		return domain.NoticeCategory{}, domain.ErrNotFound
	}
	return domain.NoticeCategory{ID: id, Name: name}, nil
}

func (s *store) UserExists(_ context.Context, id int) (bool, error) {
	_, ok := s.users[id]
	return ok, nil
}

func (s *store) FirstLoginAt(_ context.Context, id int) (*time.Time, error) {
	at, ok := s.users[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return at, nil
}

func setup() (*aluno.Service, *store) {
	s := newStore()
	return aluno.NewService(aluno.Deps{
		Subscriptions: s, Presences: s, Notices: s, Categories: s, Users: s, Tx: s,
		Now: func() time.Time { return now },
	}), s
}

func wantNotFound(t *testing.T, err error, msg string) {
	t.Helper()
	var nf *domain.NotFoundError
	if !errors.As(err, &nf) || nf.Error() != msg {
		t.Fatalf("want not found %q, got %v", msg, err)
	}
}

func TestSubscriptions(t *testing.T) {
	svc, s := setup()
	ctx := context.Background()
	got, err := svc.Subscriptions(ctx, 7)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty list expected (not nil): %v %v", got, err)
	}

	if err := svc.SetSubscriptions(ctx, 7, []int{3, 1}); err != nil {
		t.Fatal(err)
	}
	got, _ = svc.Subscriptions(ctx, 7)
	if len(got) != 2 || got[0] != (domain.NoticeCategory{ID: 3, Name: "estágio"}) || got[1].ID != 1 {
		t.Fatalf("got %v", got)
	}

	// Replaces everything.
	if err := svc.SetSubscriptions(ctx, 7, []int{2}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.subs[7], []int{2}) {
		t.Fatalf("subs %v", s.subs[7])
	}
	// Empty list unsubscribes from all.
	if err := svc.SetSubscriptions(ctx, 7, []int{}); err != nil || len(s.subs[7]) != 0 {
		t.Fatalf("subs %v %v", s.subs[7], err)
	}
}

func TestSetSubscriptionsIsAtomic(t *testing.T) {
	svc, s := setup()
	ctx := context.Background()
	_ = svc.SetSubscriptions(ctx, 7, []int{1})

	err := svc.SetSubscriptions(ctx, 7, []int{2, 99})
	wantNotFound(t, err, "NoticeCategory not found with id: 99")
	if !slices.Equal(s.subs[7], []int{1}) {
		t.Fatalf("rollback expected, subs %v", s.subs[7])
	}

	if err := svc.SetSubscriptions(ctx, 7, []int{2, 2}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplicate ids: %v", err)
	}
	if !slices.Equal(s.subs[7], []int{1}) {
		t.Fatalf("rollback expected, subs %v", s.subs[7])
	}

	wantNotFound(t, svc.SetSubscriptions(ctx, 42, []int{1}), "User not found with id: 42")
	if err := svc.SetSubscriptions(ctx, 42, nil); err != nil {
		t.Fatalf("unknown user with no categories is a no-op like the legacy loop: %v", err)
	}
}

func TestPresences(t *testing.T) {
	svc, s := setup()
	ctx := context.Background()
	if err := svc.MarkPresence(ctx, 7, 10); err != nil {
		t.Fatal(err)
	}
	if at := s.presences[[2]int{7, 10}]; !at.Equal(now) {
		t.Fatalf("marked_at %v", at)
	}
	// Idempotent: the original timestamp is kept.
	s.presences[[2]int{7, 10}] = now.Add(-time.Hour)
	if err := svc.MarkPresence(ctx, 7, 10); err != nil {
		t.Fatal(err)
	}
	if at := s.presences[[2]int{7, 10}]; !at.Equal(now.Add(-time.Hour)) {
		t.Fatal("second mark must not overwrite")
	}

	list, err := svc.Presences(ctx, 7)
	if err != nil || len(list) != 1 || !list[0].Attended || list[0].Notice.ID != 10 || s.gotCat != "evento" {
		t.Fatalf("list %+v %v", list, err)
	}

	if err := svc.RemovePresence(ctx, 7, 10); err != nil {
		t.Fatal(err)
	}
	if err := svc.RemovePresence(ctx, 7, 10); err != nil {
		t.Fatalf("remove is idempotent: %v", err)
	}
	list, _ = svc.Presences(ctx, 7)
	if list[0].Attended {
		t.Fatal("presence removed")
	}
}

func TestPresencesNeverNil(t *testing.T) {
	svc, s := setup()
	s.notices = map[int]domain.Notice{}
	list, err := svc.Presences(context.Background(), 7)
	if err != nil || list == nil {
		t.Fatalf("%v %v", list, err)
	}
}

func TestMarkPresenceErrors(t *testing.T) {
	svc, s := setup()
	ctx := context.Background()
	wantNotFound(t, svc.MarkPresence(ctx, 7, 99), "Notice not found with id: 99")

	err := svc.MarkPresence(ctx, 7, 11)
	var fe *domain.ForbiddenError
	if !errors.As(err, &fe) || fe.Message != "Presence can only be marked for 'evento' notices" {
		t.Fatalf("non-event: %v", err)
	}
	wantNotFound(t, svc.MarkPresence(ctx, 42, 10), "User not found with id: 42")

	// Soft-deleted event notices can still be marked (legacy findById).
	deleted := now
	n := s.notices[10]
	n.DeletedAt = &deleted
	s.notices[10] = n
	if err := svc.MarkPresence(ctx, 7, 10); err != nil {
		t.Fatal(err)
	}
}

func TestDashboard(t *testing.T) {
	svc, s := setup()
	ctx := context.Background()
	s.presences[[2]int{7, 10}] = now
	s.presences[[2]int{7, 11}] = now
	s.presences[[2]int{8, 10}] = now

	st, err := svc.Dashboard(ctx, 7)
	if err != nil || st != (domain.AlunoStats{EventsAttended: 2, DaysOnPlatform: 3}) {
		t.Fatalf("%+v %v", st, err)
	}
	st, err = svc.Dashboard(ctx, 8)
	if err != nil || st != (domain.AlunoStats{EventsAttended: 1, DaysOnPlatform: 0}) {
		t.Fatalf("never logged in: %+v %v", st, err)
	}
	_, err = svc.Dashboard(ctx, 42)
	wantNotFound(t, err, "User not found with id: 42")
}

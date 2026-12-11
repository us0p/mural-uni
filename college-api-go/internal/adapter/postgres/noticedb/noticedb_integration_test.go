//go:build integration

package noticedb_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"mural-uni.local/college-api-go/internal/adapter/postgres"
	"mural-uni.local/college-api-go/internal/adapter/postgres/noticedb"
	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/testsupport/pgtest"
	"mural-uni.local/college-api-go/internal/usecase/aluno"
	"mural-uni.local/college-api-go/internal/usecase/notice"
)

type fixture struct {
	pool                    *pgxpool.Pool
	notices                 *noticedb.NoticeRepository
	subs                    *noticedb.SubscriptionRepository
	presences               *noticedb.PresenceRepository
	users                   *noticedb.UserReader
	geral, evento, estagio  int
	prof, student, student2 int
}

func setup(t *testing.T) fixture {
	t.Helper()
	pool := pgtest.Pool(t)
	f := fixture{
		pool: pool, notices: noticedb.NewNoticeRepository(pool), subs: noticedb.NewSubscriptionRepository(pool),
		presences: noticedb.NewPresenceRepository(pool), users: noticedb.NewUserReader(pool),
	}
	ctx := context.Background()
	cat := func(name string) int {
		var id int
		if err := pool.QueryRow(ctx, `SELECT id FROM notice_category WHERE name = $1`, name).Scan(&id); err != nil {
			t.Fatalf("category %s: %v", name, err)
		}
		return id
	}
	f.geral, f.evento, f.estagio = cat("geral"), cat("evento"), cat("estágio")
	user := func(name, role string) int {
		var id int
		err := pool.QueryRow(ctx, `
			INSERT INTO users (username, email, role_id)
			VALUES ($1::text, $1::text || '@uni.test', (SELECT id FROM roles WHERE name = $2)) RETURNING id`, name, role).Scan(&id)
		if err != nil {
			t.Fatalf("user %s: %v", name, err)
		}
		return id
	}
	f.prof, f.student, f.student2 = user("profsilva", "professor"), user("ana", "aluno"), user("bruno", "aluno")
	return f
}

func (f fixture) create(t *testing.T, title string, cat int, at time.Time) domain.Notice {
	t.Helper()
	n, err := f.notices.CreateNotice(context.Background(), notice.NewNotice{
		UserID: f.prof, Title: title, MarkdownContent: "# " + title, CategoryID: cat, CreatedAt: at,
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

var base = time.Date(2025, 3, 1, 12, 0, 0, 123456000, time.UTC)

func TestNoticeCRUD(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	cover := "https://img/x.png"
	n, err := f.notices.CreateNotice(ctx, notice.NewNotice{
		UserID: f.prof, Title: "Semana", MarkdownContent: "md", CoverImgURL: &cover, CategoryID: f.evento, CreatedAt: base,
	})
	if err != nil {
		t.Fatal(err)
	}
	if n.ID == 0 || n.Username != "profsilva" || n.UserID != f.prof || n.Category != (domain.NoticeCategory{ID: f.evento, Name: "evento"}) ||
		*n.CoverImgURL != cover || !n.CreatedAt.Equal(base) || !n.UpdatedAt.Equal(base) || n.DeletedAt != nil {
		t.Fatalf("created %+v", n)
	}

	got, err := f.notices.GetNotice(ctx, n.ID)
	if err != nil || got.Title != "Semana" || !got.CreatedAt.Equal(base) {
		t.Fatalf("get %+v %v", got, err)
	}
	if _, err := f.notices.GetNotice(ctx, 99999); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}

	later := base.Add(time.Hour)
	up, err := f.notices.UpdateNotice(ctx, n.ID, notice.Changes{
		Title: "Nova", MarkdownContent: "md2", CategoryID: f.geral, UpdatedAt: later,
	})
	if err != nil || up.Title != "Nova" || up.CoverImgURL != nil || up.Category.Name != "geral" ||
		!up.UpdatedAt.Equal(later) || !up.CreatedAt.Equal(base) {
		t.Fatalf("update %+v %v", up, err)
	}
	if _, err := f.notices.UpdateNotice(ctx, 99999, notice.Changes{CategoryID: f.geral, UpdatedAt: later}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("update missing: %v", err)
	}
	if _, err := f.notices.CreateNotice(ctx, notice.NewNotice{UserID: f.prof, Title: "x", MarkdownContent: "y", CategoryID: 99999, CreatedAt: base}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("fk violation: %v", err)
	}

	if err := f.notices.SoftDeleteNotice(ctx, n.ID, later); err != nil {
		t.Fatal(err)
	}
	got, err = f.notices.GetNotice(ctx, n.ID)
	if err != nil || got.DeletedAt == nil || !got.DeletedAt.Equal(later) {
		t.Fatalf("soft-deleted notice is still readable: %+v %v", got, err)
	}
	if err := f.notices.SoftDeleteNotice(ctx, 99999, later); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("delete missing: %v", err)
	}
}

func TestListActiveNotices(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	a := f.create(t, "Palestra de IA", f.evento, base)
	b := f.create(t, "Vaga de estágio", f.estagio, base.Add(time.Hour))
	c := f.create(t, "Recado", f.geral, base.Add(2*time.Hour))
	d := f.create(t, "Apagado", f.geral, base.Add(3*time.Hour))
	if err := f.notices.SoftDeleteNotice(ctx, d.ID, base); err != nil {
		t.Fatal(err)
	}

	ids := func(ns []domain.Notice) []int {
		out := make([]int, len(ns))
		for i, n := range ns {
			out[i] = n.ID
		}
		return out
	}
	tests := []struct {
		search    string
		offset    int64
		limit     int
		want      []int
		wantTotal int64
	}{
		{"", 0, 10, []int{c.ID, b.ID, a.ID}, 3}, // newest first, deleted excluded
		{"", 1, 1, []int{b.ID}, 3},
		{"", 10, 10, []int{}, 3},
		{"palestra", 0, 10, []int{a.ID}, 1},            // title, case-insensitive
		{"ESTÁG", 0, 10, []int{b.ID}, 1},               // category name "estágio" (and title)
		{"GERAL", 0, 10, []int{c.ID}, 1},               // category name only
		{"profsil", 0, 10, []int{c.ID, b.ID, a.ID}, 3}, // author username
		{"apagado", 0, 10, []int{}, 0},
		{"de_IA", 0, 10, []int{a.ID}, 1}, // '_' is a wildcard, as in the legacy query
		{"nada", 0, 10, []int{}, 0},
	}
	for _, tc := range tests {
		got, total, err := f.notices.ListActiveNotices(ctx, tc.search, tc.offset, tc.limit)
		if err != nil {
			t.Fatal(err)
		}
		if g := ids(got); total != tc.wantTotal || len(g) != len(tc.want) || (len(g) > 0 && g[0] != tc.want[0]) {
			t.Fatalf("search %q offset %d: got %v total %d, want %v total %d", tc.search, tc.offset, g, total, tc.want, tc.wantTotal)
		}
		for i := range tc.want {
			if got[i].ID != tc.want[i] {
				t.Fatalf("search %q: order %v want %v", tc.search, ids(got), tc.want)
			}
		}
	}
}

func TestSubscriptions(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	for _, c := range []int{f.evento, f.geral} {
		if err := f.subs.AddSubscription(ctx, f.student, c); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.subs.AddSubscription(ctx, f.student2, f.evento); err != nil {
		t.Fatal(err)
	}
	if err := f.subs.AddSubscription(ctx, f.student, f.evento); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplicate: %v", err)
	}

	cats, err := f.subs.ListSubscribedCategories(ctx, f.student)
	if err != nil || len(cats) != 2 || cats[0].Name != "evento" || cats[1].Name != "geral" {
		t.Fatalf("%v %v", cats, err)
	}
	subs, err := f.subs.ListSubscribers(ctx, f.evento)
	if err != nil || len(subs) != 2 || subs[0] != (domain.Subscriber{Email: "ana@uni.test", Username: "ana"}) || subs[1].Username != "bruno" {
		t.Fatalf("%v %v", subs, err)
	}

	if err := f.subs.DeleteSubscriptions(ctx, f.student); err != nil {
		t.Fatal(err)
	}
	if cats, _ = f.subs.ListSubscribedCategories(ctx, f.student); len(cats) != 0 {
		t.Fatalf("not deleted: %v", cats)
	}
	if subs, _ = f.subs.ListSubscribers(ctx, f.evento); len(subs) != 1 {
		t.Fatalf("other users untouched: %v", subs)
	}
}

// TestSetSubscriptionsRollsBack runs the real use case on the real
// transaction manager: an unknown category must leave the old rows in place.
func TestSetSubscriptionsRollsBack(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	svc := aluno.NewService(aluno.Deps{
		Subscriptions: f.subs, Presences: f.presences, Notices: f.notices,
		Categories: noticedb.NewCategoryRepository(f.pool), Users: f.users, Tx: postgres.NewTxManager(f.pool),
	})
	if err := svc.SetSubscriptions(ctx, f.student, []int{f.geral}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetSubscriptions(ctx, f.student, []int{f.evento, 99999}); err == nil {
		t.Fatal("want not found")
	}
	if err := svc.SetSubscriptions(ctx, f.student, []int{f.evento, f.evento}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplicate: %v", err)
	}
	cats, err := svc.Subscriptions(ctx, f.student)
	if err != nil || len(cats) != 1 || cats[0].ID != f.geral {
		t.Fatalf("rollback expected: %v %v", cats, err)
	}
}

func TestPresences(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	ev1 := f.create(t, "Evento 1", f.evento, base)
	ev2 := f.create(t, "Evento 2", f.evento, base.Add(time.Hour))
	gone := f.create(t, "Evento apagado", f.evento, base.Add(2*time.Hour))
	f.create(t, "Geral", f.geral, base.Add(3*time.Hour))
	if err := f.notices.SoftDeleteNotice(ctx, gone.ID, base); err != nil {
		t.Fatal(err)
	}

	for range 2 { // idempotent
		if err := f.presences.AddPresence(ctx, f.student, ev1.ID, base); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.presences.AddPresence(ctx, f.student, gone.ID, base); err != nil {
		t.Fatal(err)
	}
	if err := f.presences.AddPresence(ctx, f.student2, ev2.ID, base); err != nil {
		t.Fatal(err)
	}

	ok, err := f.presences.HasPresence(ctx, f.student, ev1.ID)
	if err != nil || !ok {
		t.Fatalf("has: %v %v", ok, err)
	}
	if ok, _ = f.presences.HasPresence(ctx, f.student, ev2.ID); ok {
		t.Fatal("no presence on ev2")
	}

	list, err := f.presences.ListEventNotices(ctx, f.student, "EVENTO")
	if err != nil || len(list) != 2 || list[0].Notice.ID != ev2.ID || list[0].Attended ||
		list[1].Notice.ID != ev1.ID || !list[1].Attended || list[1].Notice.Username != "profsilva" {
		t.Fatalf("list %+v %v", list, err)
	}

	n, err := f.presences.CountPresences(ctx, f.student)
	if err != nil || n != 2 { // includes the soft-deleted notice, as the legacy count did
		t.Fatalf("count %d %v", n, err)
	}

	for range 2 { // idempotent
		if err := f.presences.RemovePresence(ctx, f.student, ev1.ID); err != nil {
			t.Fatal(err)
		}
	}
	if n, _ = f.presences.CountPresences(ctx, f.student); n != 1 {
		t.Fatalf("count after remove %d", n)
	}
}

func TestUserReader(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if ok, err := f.users.UserExists(ctx, f.student); err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	if ok, err := f.users.UserExists(ctx, 99999); err != nil || ok {
		t.Fatalf("%v %v", ok, err)
	}
	at, err := f.users.FirstLoginAt(ctx, f.student)
	if err != nil || at != nil {
		t.Fatalf("never logged in: %v %v", at, err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE users SET first_login_at = $2 WHERE id = $1`, f.student, base); err != nil {
		t.Fatal(err)
	}
	if at, err = f.users.FirstLoginAt(ctx, f.student); err != nil || at == nil || !at.Equal(base) {
		t.Fatalf("%v %v", at, err)
	}
	if _, err := f.users.FirstLoginAt(ctx, 99999); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

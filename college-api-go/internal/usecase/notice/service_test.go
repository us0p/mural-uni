package notice_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/notice"
)

var now = time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)

type memNotices struct {
	items     map[int]domain.Notice
	nextID    int
	gotSearch string
	gotOffset int64
	gotLimit  int
	list      []domain.Notice
	total     int64
	err       error
}

func newMemNotices() *memNotices {
	return &memNotices{items: map[int]domain.Notice{}, nextID: 1}
}

func (m *memNotices) ListActiveNotices(_ context.Context, search string, offset int64, limit int) ([]domain.Notice, int64, error) {
	m.gotSearch, m.gotOffset, m.gotLimit = search, offset, limit
	return m.list, m.total, m.err
}

func (m *memNotices) GetNotice(_ context.Context, id int) (domain.Notice, error) {
	n, ok := m.items[id]
	if !ok {
		return domain.Notice{}, domain.ErrNotFound
	}
	return n, nil
}

func (m *memNotices) CreateNotice(_ context.Context, in notice.NewNotice) (domain.Notice, error) {
	if m.err != nil {
		return domain.Notice{}, m.err
	}
	n := domain.Notice{
		ID: m.nextID, UserID: in.UserID, Title: in.Title, MarkdownContent: in.MarkdownContent,
		CoverImgURL: in.CoverImgURL, Category: domain.NoticeCategory{ID: in.CategoryID, Name: "evento"},
		CreatedAt: in.CreatedAt, UpdatedAt: in.CreatedAt,
	}
	m.items[n.ID] = n
	m.nextID++
	return n, nil
}

func (m *memNotices) UpdateNotice(_ context.Context, id int, c notice.Changes) (domain.Notice, error) {
	n, ok := m.items[id]
	if !ok {
		return domain.Notice{}, domain.ErrNotFound
	}
	n.Title, n.MarkdownContent, n.CoverImgURL, n.UpdatedAt = c.Title, c.MarkdownContent, c.CoverImgURL, c.UpdatedAt
	n.Category.ID = c.CategoryID
	m.items[id] = n
	return n, nil
}

func (m *memNotices) SoftDeleteNotice(_ context.Context, id int, at time.Time) error {
	n, ok := m.items[id]
	if !ok {
		return domain.ErrNotFound
	}
	n.DeletedAt = &at
	m.items[id] = n
	return nil
}

type cats map[int]string

func (c cats) GetCategory(_ context.Context, id int) (domain.NoticeCategory, error) {
	name, ok := c[id]
	if !ok {
		return domain.NoticeCategory{}, domain.ErrNotFound
	}
	return domain.NoticeCategory{ID: id, Name: name}, nil
}

type users map[int]bool

func (u users) UserExists(_ context.Context, id int) (bool, error) { return u[id], nil }

type fakeTx struct{ calls int }

func (f *fakeTx) WithinTx(ctx context.Context, fn func(context.Context) error) error {
	f.calls++
	return fn(ctx)
}

type recNotifier struct{ got []domain.Notice }

func (r *recNotifier) NoticeCreated(n domain.Notice) { r.got = append(r.got, n) }

type fixture struct {
	svc      *notice.Service
	repo     *memNotices
	tx       *fakeTx
	notifier *recNotifier
}

func setup() fixture {
	f := fixture{repo: newMemNotices(), tx: &fakeTx{}, notifier: &recNotifier{}}
	f.svc = notice.NewService(notice.Deps{
		Notices: f.repo, Categories: cats{1: "geral", 2: "evento"}, Users: users{7: true},
		Tx: f.tx, Notifier: f.notifier, Now: func() time.Time { return now },
	})
	return f
}

var (
	professor = domain.Principal{UserID: 7, Username: "prof", Role: domain.RoleProfessor}
	admin     = domain.Principal{UserID: 7, Username: "adm", Role: domain.RoleAdmin}
	student   = domain.Principal{UserID: 7, Username: "al", Role: domain.RoleAluno}
)

func intPtr(i int) *int { return &i }

func draft(cat int) domain.NoticeDraft {
	return domain.NoticeDraft{Title: "Hello", MarkdownContent: "# body", CategoryID: intPtr(cat)}
}

func wantNotFound(t *testing.T, err error, msg string) {
	t.Helper()
	var nf *domain.NotFoundError
	if !errors.As(err, &nf) || nf.Error() != msg {
		t.Fatalf("want not found %q, got %v", msg, err)
	}
}

func TestList(t *testing.T) {
	tests := []struct {
		name, search, wantSearch string
		page, size               int
		wantOffset               int64
		total                    int64
		wantPages                int
	}{
		{"no search", "", "", 0, 10, 0, 1, 1},
		{"blank search means none", "   ", "", 0, 10, 0, 0, 0},
		{"search passed verbatim", " Hello ", " Hello ", 0, 10, 0, 3, 1},
		{"pagination offset", "", "", 2, 5, 10, 11, 3},
		{"large page offset does not overflow", "", "", 1 << 30, 100, int64(1<<30) * 100, 0, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := setup()
			f.repo.total = tc.total
			p, err := f.svc.List(context.Background(), tc.search, tc.page, tc.size)
			if err != nil {
				t.Fatal(err)
			}
			if f.repo.gotSearch != tc.wantSearch || f.repo.gotOffset != tc.wantOffset || f.repo.gotLimit != tc.size {
				t.Fatalf("repo got %q %d %d", f.repo.gotSearch, f.repo.gotOffset, f.repo.gotLimit)
			}
			if p.Page != tc.page || p.Size != tc.size || p.TotalElements != tc.total || p.TotalPages != tc.wantPages || p.Content == nil {
				t.Fatalf("page %+v", p)
			}
		})
	}
}

func TestListError(t *testing.T) {
	f := setup()
	f.repo.err = errors.New("db down")
	if _, err := f.svc.List(context.Background(), "", 0, 10); err == nil {
		t.Fatal("want error")
	}
}

func TestGet(t *testing.T) {
	f := setup()
	deleted := now
	f.repo.items[3] = domain.Notice{ID: 3, DeletedAt: &deleted}
	n, err := f.svc.Get(context.Background(), 3)
	if err != nil || n.ID != 3 {
		t.Fatalf("soft-deleted notices are still returned: %v", err)
	}
	_, err = f.svc.Get(context.Background(), 99)
	wantNotFound(t, err, "Notice not found with id: 99")
}

func TestCreate(t *testing.T) {
	f := setup()
	cover := "http://img"
	d := draft(2)
	d.CoverImgURL = &cover
	n, err := f.svc.Create(context.Background(), professor, d)
	if err != nil {
		t.Fatal(err)
	}
	if n.UserID != 7 || n.Title != "Hello" || n.Category.ID != 2 || *n.CoverImgURL != cover ||
		!n.CreatedAt.Equal(now) || !n.UpdatedAt.Equal(now) || n.DeletedAt != nil {
		t.Fatalf("created %+v", n)
	}
	if f.tx.calls != 1 {
		t.Fatalf("create must run in a transaction")
	}
	if len(f.notifier.got) != 1 || f.notifier.got[0].ID != n.ID {
		t.Fatalf("notifier not called after commit: %+v", f.notifier.got)
	}
	if _, err := f.svc.Create(context.Background(), admin, draft(1)); err != nil {
		t.Fatalf("admin may create: %v", err)
	}
}

func TestCreateErrors(t *testing.T) {
	tests := []struct {
		name    string
		actor   domain.Principal
		draft   domain.NoticeDraft
		check   func(t *testing.T, err error)
		repoErr error
	}{
		{"aluno forbidden", student, draft(1), func(t *testing.T, err error) {
			t.Helper()
			if !errors.Is(err, domain.ErrForbidden) {
				t.Fatalf("got %v", err)
			}
		}, nil},
		{"anonymous forbidden", domain.Principal{}, draft(1), func(t *testing.T, err error) {
			t.Helper()
			if !errors.Is(err, domain.ErrForbidden) {
				t.Fatalf("got %v", err)
			}
		}, nil},
		{"invalid draft", professor, domain.NoticeDraft{CategoryID: intPtr(1)}, func(t *testing.T, err error) {
			t.Helper()
			if !errors.Is(err, domain.ErrInvalid) {
				t.Fatalf("got %v", err)
			}
		}, nil},
		{"unknown user", domain.Principal{UserID: 8, Role: domain.RoleAdmin}, draft(1), func(t *testing.T, err error) {
			t.Helper()
			wantNotFound(t, err, "User not found with id: 8")
		}, nil},
		{"unknown category", professor, draft(9), func(t *testing.T, err error) {
			t.Helper()
			wantNotFound(t, err, "NoticeCategory not found with id: 9")
		}, nil},
		{"insert fails", professor, draft(1), func(t *testing.T, err error) {
			t.Helper()
			if !errors.Is(err, domain.ErrConflict) {
				t.Fatalf("got %v", err)
			}
		}, domain.ErrConflict},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := setup()
			f.repo.err = tc.repoErr
			_, err := f.svc.Create(context.Background(), tc.actor, tc.draft)
			tc.check(t, err)
			if len(f.notifier.got) != 0 {
				t.Fatal("no notification for a failed create")
			}
		})
	}
}

func TestUpdate(t *testing.T) {
	f := setup()
	deleted := now.Add(-time.Hour)
	f.repo.items[1] = domain.Notice{ID: 1, Title: "old", DeletedAt: &deleted, CreatedAt: now.Add(-time.Hour)}
	n, err := f.svc.Update(context.Background(), professor, 1, draft(2))
	if err != nil {
		t.Fatal(err)
	}
	if n.Title != "Hello" || n.Category.ID != 2 || !n.UpdatedAt.Equal(now) || n.DeletedAt == nil {
		t.Fatalf("updated %+v", n)
	}
	if f.tx.calls != 1 {
		t.Fatal("update must run in a transaction")
	}

	_, err = f.svc.Update(context.Background(), professor, 5, draft(9))
	wantNotFound(t, err, "Notice not found with id: 5") // notice checked before category
	_, err = f.svc.Update(context.Background(), professor, 1, draft(9))
	wantNotFound(t, err, "NoticeCategory not found with id: 9")
	if _, err = f.svc.Update(context.Background(), student, 1, draft(1)); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("aluno: %v", err)
	}
	if _, err = f.svc.Update(context.Background(), professor, 1, domain.NoticeDraft{}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("invalid: %v", err)
	}
}

func TestDelete(t *testing.T) {
	f := setup()
	f.repo.items[1] = domain.Notice{ID: 1}
	if err := f.svc.Delete(context.Background(), professor, 1); err != nil {
		t.Fatal(err)
	}
	if d := f.repo.items[1].DeletedAt; d == nil || !d.Equal(now) {
		t.Fatalf("deleted_at %v", d)
	}
	wantNotFound(t, f.svc.Delete(context.Background(), admin, 2), "Notice not found with id: 2")
	if err := f.svc.Delete(context.Background(), student, 1); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("aluno: %v", err)
	}
}

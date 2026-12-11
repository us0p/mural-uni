package category_test

import (
	"context"
	"errors"
	"testing"

	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/category"
)

// memRepo enforces the same constraints as the database.
type memRepo struct {
	items  map[int]string
	nextID int
	inUse  map[int]bool
	calls  int
}

func newMemRepo() *memRepo {
	return &memRepo{items: map[int]string{1: "geral", 2: "evento"}, nextID: 3, inUse: map[int]bool{}}
}

func (m *memRepo) ListCategories(context.Context) ([]domain.NoticeCategory, error) {
	var out []domain.NoticeCategory
	for id := 1; id < m.nextID; id++ {
		if n, ok := m.items[id]; ok {
			out = append(out, domain.NoticeCategory{ID: id, Name: n})
		}
	}
	return out, nil
}

func (m *memRepo) GetCategory(_ context.Context, id int) (domain.NoticeCategory, error) {
	n, ok := m.items[id]
	if !ok {
		return domain.NoticeCategory{}, domain.ErrNotFound
	}
	return domain.NoticeCategory{ID: id, Name: n}, nil
}

func (m *memRepo) taken(name string, except int) bool {
	for id, n := range m.items {
		if n == name && id != except {
			return true
		}
	}
	return false
}

func (m *memRepo) CreateCategory(_ context.Context, name string) (domain.NoticeCategory, error) {
	m.calls++
	if m.taken(name, 0) {
		return domain.NoticeCategory{}, domain.ErrConflict
	}
	id := m.nextID
	m.nextID++
	m.items[id] = name
	return domain.NoticeCategory{ID: id, Name: name}, nil
}

func (m *memRepo) UpdateCategory(_ context.Context, id int, name string) (domain.NoticeCategory, error) {
	m.calls++
	if _, ok := m.items[id]; !ok {
		return domain.NoticeCategory{}, domain.ErrNotFound
	}
	if m.taken(name, id) {
		return domain.NoticeCategory{}, domain.ErrConflict
	}
	m.items[id] = name
	return domain.NoticeCategory{ID: id, Name: name}, nil
}

func (m *memRepo) DeleteCategory(_ context.Context, id int) error {
	if _, ok := m.items[id]; !ok {
		return domain.ErrNotFound
	}
	if m.inUse[id] {
		return domain.ErrConflict
	}
	delete(m.items, id)
	return nil
}

var ctx = context.Background()

func TestListNeverNil(t *testing.T) {
	repo := newMemRepo()
	repo.items = map[int]string{}
	cats, err := category.NewService(repo).List(ctx)
	if err != nil || cats == nil {
		t.Fatalf("got %v %v", cats, err)
	}
}

func TestNotFoundCarriesResourceAndID(t *testing.T) {
	svc := category.NewService(newMemRepo())
	for name, call := range map[string]func() error{
		"get":    func() error { _, err := svc.Get(ctx, 99); return err },
		"update": func() error { _, err := svc.Update(ctx, 99, "x"); return err },
		"delete": func() error { return svc.Delete(ctx, 99) },
	} {
		err := call()
		var nf *domain.NotFoundError
		if !errors.As(err, &nf) || err.Error() != "NoticeCategory not found with id: 99" {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestValidationRunsBeforePersistence(t *testing.T) {
	repo := newMemRepo()
	svc := category.NewService(repo)
	if _, err := svc.Create(ctx, "  "); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("create: %v", err)
	}
	if _, err := svc.Update(ctx, 1, "this name is way too long"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("update: %v", err)
	}
	if repo.calls != 0 {
		t.Fatal("invalid input must not reach the repository")
	}
}

func TestConflicts(t *testing.T) {
	repo := newMemRepo()
	svc := category.NewService(repo)
	if _, err := svc.Create(ctx, "geral"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplicate create: %v", err)
	}
	if _, err := svc.Update(ctx, 2, "geral"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplicate rename: %v", err)
	}
	repo.inUse[2] = true
	if err := svc.Delete(ctx, 2); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("in-use delete: %v", err)
	}
}

func TestHappyPath(t *testing.T) {
	svc := category.NewService(newMemRepo())
	c, err := svc.Create(ctx, "estágio")
	if err != nil || c.ID != 3 {
		t.Fatalf("create: %+v %v", c, err)
	}
	if c, err = svc.Update(ctx, 3, "estágios"); err != nil || c.Name != "estágios" {
		t.Fatalf("update: %+v %v", c, err)
	}
	if err := svc.Delete(ctx, 3); err != nil {
		t.Fatalf("delete: %v", err)
	}
}

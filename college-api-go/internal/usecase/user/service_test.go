package user_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/user"
)

var (
	ctx = context.Background()
	t0  = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
)

func ptr[T any](v T) *T { return &v }

var roles = map[int]domain.Role{1: {ID: 1, Name: "admin"}, 3: {ID: 3, Name: "aluno"}}

type memRoles struct{}

func (memRoles) RoleByID(_ context.Context, id int) (domain.Role, error) {
	r, ok := roles[id]
	if !ok {
		return domain.Role{}, domain.ErrNotFound
	}
	return r, nil
}

// memUsers enforces username/email uniqueness and the document-recipient FK.
type memUsers struct {
	items      map[int]domain.User
	nextID     int
	recipients map[int]bool
	lastQuery  domain.UserQuery
}

func newUsers() *memUsers {
	return &memUsers{items: map[int]domain.User{
		1: {ID: 1, Username: "admin", Email: "admin@test.com", Role: roles[1], TokenVersion: 1},
	}, nextID: 2, recipients: map[int]bool{}}
}

func (m *memUsers) ListUsers(_ context.Context, q domain.UserQuery) ([]domain.User, int64, error) {
	m.lastQuery = q
	return []domain.User{m.items[1]}, 21, nil
}

func (m *memUsers) ListStudents(_ context.Context, q domain.UserQuery) ([]domain.User, int64, error) {
	m.lastQuery = q
	return nil, 0, nil
}

func (m *memUsers) UserByID(_ context.Context, id int) (domain.User, error) {
	u, ok := m.items[id]
	if !ok {
		return domain.User{}, domain.ErrNotFound
	}
	return u, nil
}

func (m *memUsers) conflicts(u domain.User) bool {
	for id, x := range m.items {
		if id != u.ID && (x.Username == u.Username || x.Email == u.Email) {
			return true
		}
	}
	return false
}

func (m *memUsers) InsertUser(_ context.Context, u domain.User) (int, error) {
	if m.conflicts(u) {
		return 0, domain.ErrConflict
	}
	u.ID = m.nextID
	m.nextID++
	m.items[u.ID] = u
	return u.ID, nil
}

func (m *memUsers) UpdateUser(_ context.Context, u domain.User) error {
	if m.conflicts(u) {
		return domain.ErrConflict
	}
	m.items[u.ID] = u
	return nil
}

func (m *memUsers) DeleteUser(_ context.Context, id int) error {
	if _, ok := m.items[id]; !ok {
		return domain.ErrNotFound
	}
	if m.recipients[id] {
		return domain.ErrConflict
	}
	delete(m.items, id)
	return nil
}

type memResets struct {
	items []domain.PasswordResetToken
	err   error
}

func (m *memResets) CreateResetToken(_ context.Context, t domain.PasswordResetToken) error {
	if m.err != nil {
		return m.err
	}
	m.items = append(m.items, t)
	return nil
}

type sent struct{ to, subject, html string }

// fakeMailer records whether the transaction was still open when it was called.
type fakeMailer struct {
	tx   *fakeTx
	sent []sent
	err  error
	inTx []bool
}

func (f *fakeMailer) Send(_ context.Context, to, subject, html string) error {
	f.sent = append(f.sent, sent{to, subject, html})
	f.inTx = append(f.inTx, f.tx.open)
	return f.err
}

type fakeTx struct{ open bool }

func (f *fakeTx) WithinTx(ctx context.Context, fn func(context.Context) error) error {
	f.open = true
	defer func() { f.open = false }()
	return fn(ctx)
}

type fixture struct {
	users  *memUsers
	resets *memResets
	mailer *fakeMailer
	svc    *user.Service
}

func newFixture() *fixture {
	tx := &fakeTx{}
	f := &fixture{users: newUsers(), resets: &memResets{}, mailer: &fakeMailer{tx: tx}}
	f.svc = user.NewService(f.users, memRoles{}, f.resets, f.mailer, tx, user.Config{
		FrontendURL: "http://localhost:3000", ResetTokenExpiry: 24 * time.Hour,
	}).WithClock(func() time.Time { return t0 }).
		WithTokenSource(func() (string, error) { return "raw", nil })
	return f
}

func validInput() domain.UserInput {
	return domain.UserInput{
		Username: "alice", Email: "alice@example.com", PhoneNumber: ptr("11999990000"), RA: ptr("RA001"), RoleID: ptr(3),
	}
}

func TestListComputesPage(t *testing.T) {
	f := newFixture()
	p, err := f.svc.List(ctx, domain.UserQuery{Search: "adm", Page: 2, Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	if p.Page != 2 || p.Size != 10 || p.TotalElements != 21 || p.TotalPages != 3 || len(p.Content) != 1 {
		t.Fatalf("page %+v", p)
	}
	if f.users.lastQuery.Search != "adm" {
		t.Fatal("query not forwarded")
	}
}

func TestStudentsEmptyPage(t *testing.T) {
	p, err := newFixture().svc.Students(ctx, domain.UserQuery{Page: 0, Size: 20})
	if err != nil {
		t.Fatal(err)
	}
	if p.Content == nil || len(p.Content) != 0 || p.TotalPages != 0 || p.TotalElements != 0 {
		t.Fatalf("page %+v", p)
	}
}

func TestGet(t *testing.T) {
	f := newFixture()
	if u, err := f.svc.Get(ctx, 1); err != nil || u.Username != "admin" {
		t.Fatalf("%+v %v", u, err)
	}
	if _, err := f.svc.Get(ctx, 99); err == nil || err.Error() != "User not found with id: 99" {
		t.Fatalf("got %v", err)
	}
}

func TestCreateStoresUserThenEmailsSetPasswordLink(t *testing.T) {
	f := newFixture()
	u, err := f.svc.Create(ctx, validInput())
	if err != nil {
		t.Fatal(err)
	}
	if u.ID != 2 || u.Role.Name != "aluno" || *u.RA != "RA001" || *u.PhoneNumber != "11999990000" || u.PasswordHash != nil {
		t.Fatalf("user %+v", u)
	}
	tok := f.resets.items[0]
	if tok.UserID != 2 || tok.TokenHash != domain.HashResetToken("raw") || !tok.ExpiresAt.Equal(t0.Add(24*time.Hour)) {
		t.Fatalf("token %+v", tok)
	}
	m := f.mailer.sent[0]
	if m.to != "alice@example.com" || m.subject != "Defina sua senha - Portal Universitário" ||
		!strings.Contains(m.html, "http://localhost:3000/criar-senha?token=raw") || !strings.Contains(m.html, "Olá, alice!") {
		t.Fatalf("mail %+v", m)
	}
	if f.mailer.inTx[0] {
		t.Fatal("email must be sent after the commit")
	}
}

func TestCreateSwallowsEmailFailures(t *testing.T) {
	for name, setup := range map[string]func(*fixture){
		"mailer": func(f *fixture) { f.mailer.err = errors.New("resend down") },
		"token":  func(f *fixture) { f.resets.err = errors.New("db") },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture()
			setup(f)
			u, err := f.svc.Create(ctx, validInput())
			if err != nil || u.ID != 2 {
				t.Fatalf("user must still be created: %v", err)
			}
			if _, ok := f.users.items[2]; !ok {
				t.Fatal("user rolled back")
			}
		})
	}
}

func TestCreateErrors(t *testing.T) {
	tests := []struct {
		name string
		edit func(*domain.UserInput)
		want error
		msg  string
	}{
		{"unknown role", func(in *domain.UserInput) { in.RoleID = ptr(99) }, domain.ErrNotFound, "Role not found with id: 99"},
		{"duplicate email", func(in *domain.UserInput) { in.Email = "admin@test.com" }, domain.ErrConflict, ""},
		{"missing role", func(in *domain.UserInput) { in.RoleID = nil }, domain.ErrInvalid, "roleId: must not be null"},
		{"blank username", func(in *domain.UserInput) { in.Username = "  " }, domain.ErrInvalid, "username: must not be blank"},
		{"long username", func(in *domain.UserInput) { in.Username = strings.Repeat("a", 21) }, domain.ErrInvalid, "username: size must be between 0 and 20"},
		{"long ra", func(in *domain.UserInput) { in.RA = ptr("12345678901") }, domain.ErrInvalid, "ra: size must be between 0 and 10"},
		{"long phone", func(in *domain.UserInput) { in.PhoneNumber = ptr(strings.Repeat("1", 21)) }, domain.ErrInvalid, "phoneNumber: size must be between 0 and 20"},
		{"bad email", func(in *domain.UserInput) { in.Email = "nope" }, domain.ErrInvalid, "email: must be a well-formed email address"},
		{
			"everything wrong", func(in *domain.UserInput) { *in = domain.UserInput{} }, domain.ErrInvalid,
			"username: must not be blank, roleId: must not be null, email: must not be blank",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture()
			in := validInput()
			tt.edit(&in)
			_, err := f.svc.Create(ctx, in)
			if !errors.Is(err, tt.want) || (tt.msg != "" && err.Error() != tt.msg) {
				t.Fatalf("got %v", err)
			}
			if len(f.mailer.sent) != 0 || len(f.users.items) != 1 {
				t.Fatal("side effects on failure")
			}
		})
	}
}

func TestUpdate(t *testing.T) {
	f := newFixture()
	in := validInput()
	in.RoleID = ptr(1)
	u, err := f.svc.Update(ctx, 1, in)
	if err != nil {
		t.Fatal(err)
	}
	if u.ID != 1 || u.Username != "alice" || u.Role.Name != "admin" || f.users.items[1].Email != "alice@example.com" {
		t.Fatalf("user %+v", u)
	}
	if len(f.mailer.sent) != 0 {
		t.Fatal("update must not email")
	}
}

func TestUpdateUnknownUserWinsOverUnknownRole(t *testing.T) {
	in := validInput()
	in.RoleID = ptr(99)
	_, err := newFixture().svc.Update(ctx, 42, in)
	if err == nil || err.Error() != "User not found with id: 42" {
		t.Fatalf("got %v", err)
	}
	_, err = newFixture().svc.Update(ctx, 1, in)
	if err == nil || err.Error() != "Role not found with id: 99" {
		t.Fatalf("got %v", err)
	}
}

func TestDelete(t *testing.T) {
	f := newFixture()
	_, _ = f.svc.Create(ctx, validInput())
	f.users.recipients[2] = true

	var forbidden *domain.ForbiddenError
	if err := f.svc.Delete(ctx, 1, 1); !errors.As(err, &forbidden) || forbidden.Message != "Você não pode excluir sua própria conta." {
		t.Fatalf("self delete: %v", err)
	}
	if err := f.svc.Delete(ctx, 99, 1); err == nil || err.Error() != "User not found with id: 99" {
		t.Fatalf("missing: %v", err)
	}
	if err := f.svc.Delete(ctx, 2, 1); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("recipient FK: %v", err)
	}
	f.users.recipients[2] = false
	if err := f.svc.Delete(ctx, 2, 1); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.users.items[2]; ok {
		t.Fatal("not deleted")
	}
}

package auth_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/auth"
)

var (
	ctx = context.Background()
	t0  = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
)

func ptr[T any](v T) *T { return &v }

// ---- fakes ----

type memUsers struct {
	byID    map[int]*domain.User
	failGet error
}

func newUsers(us ...domain.User) *memUsers {
	m := &memUsers{byID: map[int]*domain.User{}}
	for i := range us {
		u := us[i]
		m.byID[u.ID] = &u
	}
	return m
}

func (m *memUsers) find(match func(*domain.User) bool) (domain.User, error) {
	if m.failGet != nil {
		return domain.User{}, m.failGet
	}
	for _, u := range m.byID {
		if match(u) {
			return *u, nil
		}
	}
	return domain.User{}, domain.ErrNotFound
}

func (m *memUsers) UserByUsername(_ context.Context, n string) (domain.User, error) {
	return m.find(func(u *domain.User) bool { return u.Username == n })
}

func (m *memUsers) UserByEmail(_ context.Context, e string) (domain.User, error) {
	return m.find(func(u *domain.User) bool { return u.Email == e })
}

func (m *memUsers) UserByID(_ context.Context, id int) (domain.User, error) {
	return m.find(func(u *domain.User) bool { return u.ID == id })
}

func (m *memUsers) SetFirstLoginAt(_ context.Context, id int, at time.Time) error {
	if u := m.byID[id]; u.FirstLoginAt == nil {
		u.FirstLoginAt = &at
	}
	return nil
}

func (m *memUsers) IncrementTokenVersion(_ context.Context, id int) error {
	if u, ok := m.byID[id]; ok {
		u.TokenVersion++
	}
	return nil
}

func (m *memUsers) UpdatePasswordHash(_ context.Context, id int, h string) error {
	m.byID[id].PasswordHash = &h
	return nil
}

type memResets struct {
	items     []domain.PasswordResetToken
	failWrite error
}

func (m *memResets) ResetTokenByHash(_ context.Context, h string) (domain.PasswordResetToken, error) {
	for _, t := range m.items {
		if t.TokenHash == h {
			return t, nil
		}
	}
	return domain.PasswordResetToken{}, domain.ErrNotFound
}

func (m *memResets) MarkResetTokenUsed(_ context.Context, id int, at time.Time) error {
	for i := range m.items {
		if m.items[i].ID == id {
			m.items[i].UsedAt = &at
		}
	}
	return nil
}

func (m *memResets) InvalidateUnusedResetTokens(_ context.Context, userID int, at time.Time) error {
	for i := range m.items {
		if m.items[i].UserID == userID && m.items[i].UsedAt == nil {
			m.items[i].UsedAt = &at
		}
	}
	return nil
}

func (m *memResets) CreateResetToken(_ context.Context, t domain.PasswordResetToken) error {
	if m.failWrite != nil {
		return m.failWrite
	}
	t.ID = len(m.items) + 1
	m.items = append(m.items, t)
	return nil
}

type fakeIssuer struct{ issued []domain.Credentials }

func (f *fakeIssuer) Issue(c domain.Credentials) (string, error) {
	f.issued = append(f.issued, c)
	return "jwt-" + c.Principal.Username, nil
}

// plainHasher "hashes" by prefixing.
type plainHasher struct{}

func (plainHasher) Hash(p string) (string, error) { return "h:" + p, nil }
func (plainHasher) Matches(p, h string) bool      { return h == "h:"+p }

type sent struct{ to, subject, html string }

type fakeMailer struct {
	sent []sent
	err  error
}

func (f *fakeMailer) Send(_ context.Context, to, subject, html string) error {
	f.sent = append(f.sent, sent{to, subject, html})
	return f.err
}

type fakeTx struct{ calls int }

func (f *fakeTx) WithinTx(ctx context.Context, fn func(context.Context) error) error {
	f.calls++
	return fn(ctx)
}

type fixture struct {
	users  *memUsers
	resets *memResets
	tokens *fakeIssuer
	mailer *fakeMailer
	svc    *auth.Service
}

func alice() domain.User {
	return domain.User{
		ID: 1, Username: "alice", Email: "alice@test.com", PasswordHash: ptr("h:secret123"),
		Role: domain.Role{ID: 3, Name: "aluno"}, TokenVersion: 4, RA: ptr("RA1"),
	}
}

func newFixture(us ...domain.User) *fixture {
	f := &fixture{users: newUsers(us...), resets: &memResets{}, tokens: &fakeIssuer{}, mailer: &fakeMailer{}}
	f.svc = auth.NewService(f.users, f.resets, f.tokens, plainHasher{}, f.mailer, &fakeTx{}, auth.Config{
		FrontendURL: "http://front", ResetTokenExpiry: 24 * time.Hour,
	}).WithClock(func() time.Time { return t0 }).
		WithTokenSource(func() (string, error) { return "raw-token", nil })
	return f
}

// ---- login ----

func TestLoginIssuesTokenWithTokenVersionAndRecordsFirstLogin(t *testing.T) {
	f := newFixture(alice())
	s, err := f.svc.Login(ctx, "alice", "secret123")
	if err != nil {
		t.Fatal(err)
	}
	if s.Token != "jwt-alice" || s.User.ID != 1 || s.User.Role.Name != "aluno" {
		t.Fatalf("session %+v", s)
	}
	want := domain.Credentials{Principal: domain.Principal{Username: "alice", UserID: 1, Role: "aluno"}, TokenVersion: 4}
	if f.tokens.issued[0] != want {
		t.Fatalf("issued %+v", f.tokens.issued[0])
	}
	if got := f.users.byID[1]; got.FirstLoginAt == nil || !got.FirstLoginAt.Equal(t0) || got.TokenVersion != 4 {
		t.Fatalf("login must set first_login_at and keep token_version: %+v", got)
	}
}

func TestLoginKeepsExistingFirstLogin(t *testing.T) {
	u := alice()
	earlier := t0.Add(-48 * time.Hour)
	u.FirstLoginAt = &earlier
	f := newFixture(u)
	if _, err := f.svc.Login(ctx, "alice", "secret123"); err != nil {
		t.Fatal(err)
	}
	if !f.users.byID[1].FirstLoginAt.Equal(earlier) {
		t.Fatal("first_login_at overwritten")
	}
}

func TestLoginFailures(t *testing.T) {
	noPassword := alice()
	noPassword.PasswordHash = nil
	tests := []struct {
		name, user, pass string
		users            []domain.User
		want             error
	}{
		{"unknown user", "bob", "secret123", []domain.User{alice()}, domain.ErrInvalidCredentials},
		{"wrong password", "alice", "nope", []domain.User{alice()}, domain.ErrInvalidCredentials},
		{"username is case-sensitive", "Alice", "secret123", []domain.User{alice()}, domain.ErrInvalidCredentials},
		{"no password yet", "alice", "secret123", []domain.User{noPassword}, domain.ErrInvalidCredentials},
		{"blank username", " ", "secret123", nil, domain.ErrInvalid},
		{"blank password", "alice", "", nil, domain.ErrInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(tt.users...)
			_, err := f.svc.Login(ctx, tt.user, tt.pass)
			if !errors.Is(err, tt.want) {
				t.Fatalf("got %v", err)
			}
			if len(f.tokens.issued) != 0 {
				t.Fatal("token issued")
			}
		})
	}
}

func TestLoginValidationMessage(t *testing.T) {
	_, err := newFixture().svc.Login(ctx, "", "")
	if err == nil || err.Error() != "username: must not be blank, password: must not be blank" {
		t.Fatalf("got %v", err)
	}
}

// ---- refresh (/me) ----

func TestRefreshUsesTokenSubjectAndDatabaseRoleAndVersion(t *testing.T) {
	f := newFixture(alice())
	s, err := f.svc.Refresh(ctx, domain.Principal{Username: "old-name", UserID: 1, Role: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	want := domain.Credentials{Principal: domain.Principal{Username: "old-name", UserID: 1, Role: "aluno"}, TokenVersion: 4}
	if f.tokens.issued[0] != want || s.User.Username != "alice" {
		t.Fatalf("issued %+v user %+v", f.tokens.issued[0], s.User)
	}
}

func TestRefreshUnknownUser(t *testing.T) {
	_, err := newFixture().svc.Refresh(ctx, domain.Principal{UserID: 9})
	if err == nil || err.Error() != "User not found with id: 9" {
		t.Fatalf("got %v", err)
	}
}

// ---- logout ----

func TestLogoutBumpsTokenVersion(t *testing.T) {
	f := newFixture(alice())
	if err := f.svc.Logout(ctx, &domain.Principal{UserID: 1}); err != nil {
		t.Fatal(err)
	}
	if f.users.byID[1].TokenVersion != 5 {
		t.Fatal("token_version not bumped")
	}
	if err := f.svc.Logout(ctx, nil); err != nil {
		t.Fatal("anonymous logout must succeed")
	}
	if f.users.byID[1].TokenVersion != 5 {
		t.Fatal("anonymous logout touched users")
	}
}

// ---- set-password ----

func resetFor(userID int, raw string, expires time.Time, used *time.Time) domain.PasswordResetToken {
	return domain.PasswordResetToken{ID: 1, UserID: userID, TokenHash: domain.HashResetToken(raw), ExpiresAt: expires, UsedAt: used}
}

func TestSetPasswordConsumesToken(t *testing.T) {
	f := newFixture(alice())
	f.resets.items = []domain.PasswordResetToken{resetFor(1, "tok", t0.Add(time.Hour), nil)}
	if err := f.svc.SetPassword(ctx, "tok", "newpassword"); err != nil {
		t.Fatal(err)
	}
	u := f.users.byID[1]
	if *u.PasswordHash != "h:newpassword" || u.TokenVersion != 5 {
		t.Fatalf("user %+v", u)
	}
	if used := f.resets.items[0].UsedAt; used == nil || !used.Equal(t0) {
		t.Fatal("token not marked used")
	}
	if err := f.svc.SetPassword(ctx, "tok", "another-one"); !errors.Is(err, domain.ErrInvalidResetToken) {
		t.Fatalf("reuse: %v", err)
	}
}

func TestSetPasswordRejects(t *testing.T) {
	used := t0.Add(-time.Minute)
	tests := []struct {
		name, token, password string
		stored                domain.PasswordResetToken
		want                  error
		msg                   string
	}{
		{"unknown token", "other", "newpassword", resetFor(1, "tok", t0.Add(time.Hour), nil), domain.ErrInvalidResetToken, ""},
		{"expired", "tok", "newpassword", resetFor(1, "tok", t0.Add(-time.Second), nil), domain.ErrInvalidResetToken, ""},
		{"used", "tok", "newpassword", resetFor(1, "tok", t0.Add(time.Hour), &used), domain.ErrInvalidResetToken, ""},
		{"short password", "tok", "1234567", resetFor(1, "tok", t0.Add(time.Hour), nil), domain.ErrInvalid, "password: size must be between 8 and 72"},
		{"73 chars", "tok", strings.Repeat("a", 73), resetFor(1, "tok", t0.Add(time.Hour), nil), domain.ErrInvalid, "password: size must be between 8 and 72"},
		{"blank token", "", "newpassword", resetFor(1, "tok", t0.Add(time.Hour), nil), domain.ErrInvalid, "token: must not be blank"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(alice())
			f.resets.items = []domain.PasswordResetToken{tt.stored}
			err := f.svc.SetPassword(ctx, tt.token, tt.password)
			if !errors.Is(err, tt.want) || (tt.msg != "" && err.Error() != tt.msg) {
				t.Fatalf("got %v", err)
			}
			if *f.users.byID[1].PasswordHash != "h:secret123" || f.users.byID[1].TokenVersion != 4 {
				t.Fatal("user changed")
			}
		})
	}
}

func TestSetPasswordAcceptsExactlyAtExpiry(t *testing.T) {
	f := newFixture(alice())
	f.resets.items = []domain.PasswordResetToken{resetFor(1, "tok", t0, nil)}
	if err := f.svc.SetPassword(ctx, "tok", "newpassword"); err != nil {
		t.Fatalf("Java uses expiresAt.isBefore(now): %v", err)
	}
}

func TestSetPasswordAccepts72MultibyteChars(t *testing.T) {
	f := newFixture(alice())
	f.resets.items = []domain.PasswordResetToken{resetFor(1, "tok", t0.Add(time.Hour), nil)}
	if err := f.svc.SetPassword(ctx, "tok", strings.Repeat("é", 72)); err != nil {
		t.Fatalf("72 UTF-16 units are allowed: %v", err)
	}
}

// ---- forgot-password ----

func TestRequestPasswordResetSendsLinkAndInvalidatesOlderTokens(t *testing.T) {
	f := newFixture(alice())
	f.resets.items = []domain.PasswordResetToken{resetFor(1, "older", t0.Add(time.Hour), nil)}
	if err := f.svc.RequestPasswordReset(ctx, "alice@test.com"); err != nil {
		t.Fatal(err)
	}
	if f.resets.items[0].UsedAt == nil || !f.resets.items[0].UsedAt.Equal(t0) {
		t.Fatal("older token not invalidated")
	}
	created := f.resets.items[1]
	if created.UserID != 1 || created.TokenHash != domain.HashResetToken("raw-token") ||
		!created.ExpiresAt.Equal(t0.Add(24*time.Hour)) || created.UsedAt != nil {
		t.Fatalf("created %+v", created)
	}
	if len(created.TokenHash) != 64 {
		t.Fatal("hash must be sha-256 hex")
	}
	m := f.mailer.sent[0]
	if m.to != "alice@test.com" || m.subject != "Redefinição de senha - Portal Universitário" {
		t.Fatalf("mail %+v", m)
	}
	if !strings.Contains(m.html, "http://front/redefinir-senha?token=raw-token") || !strings.Contains(m.html, "Olá, alice!") {
		t.Fatalf("html %s", m.html)
	}
}

func TestRequestPasswordResetNeverRevealsExistence(t *testing.T) {
	tests := []struct {
		name  string
		email string
		setup func(*fixture)
	}{
		{"unknown email", "nobody@test.com", func(*fixture) {}},
		{"email is case-sensitive", "ALICE@test.com", func(*fixture) {}},
		{"mailer fails", "alice@test.com", func(f *fixture) { f.mailer.err = errors.New("resend down") }},
		{"token insert fails", "alice@test.com", func(f *fixture) { f.resets.failWrite = errors.New("db") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(alice())
			tt.setup(f)
			if err := f.svc.RequestPasswordReset(ctx, tt.email); err != nil {
				t.Fatalf("must succeed, got %v", err)
			}
		})
	}
}

func TestRequestPasswordResetNoEmailWhenTokenNotStored(t *testing.T) {
	f := newFixture(alice())
	f.resets.failWrite = errors.New("db")
	_ = f.svc.RequestPasswordReset(ctx, "alice@test.com")
	if len(f.mailer.sent) != 0 {
		t.Fatal("email sent with an unusable token")
	}
}

func TestRequestPasswordResetValidation(t *testing.T) {
	f := newFixture(alice())
	for email, msg := range map[string]string{
		"":          "email: must not be blank",
		"not-email": "email: must be a well-formed email address",
	} {
		if err := f.svc.RequestPasswordReset(ctx, email); err == nil || err.Error() != msg {
			t.Fatalf("%q: %v", email, err)
		}
	}
}

func TestRequestPasswordResetLookupErrorPropagates(t *testing.T) {
	f := newFixture(alice())
	f.users.failGet = errors.New("db down")
	if err := f.svc.RequestPasswordReset(ctx, "x@test.com"); err == nil {
		t.Fatal("lookup failures are 500 for every address")
	}
}

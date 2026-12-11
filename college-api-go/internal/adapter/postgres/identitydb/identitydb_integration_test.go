//go:build integration

package identitydb_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"mural-uni.local/college-api-go/internal/adapter/postgres"
	"mural-uni.local/college-api-go/internal/adapter/postgres/identitydb"
	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/testsupport/pgtest"
)

var ctx = context.Background()

func ptr[T any](v T) *T { return &v }

func roleID(t *testing.T, pool *pgxpool.Pool, name string) domain.Role {
	t.Helper()
	r, err := identitydb.NewRoleRepository(pool).RoleByName(ctx, name)
	if err != nil {
		t.Fatalf("role %s: %v", name, err)
	}
	return r
}

func insert(t *testing.T, repo *identitydb.UserRepository, u domain.User) int {
	t.Helper()
	id, err := repo.InsertUser(ctx, u)
	if err != nil {
		t.Fatalf("insert %s: %v", u.Username, err)
	}
	return id
}

func TestUserCRUD(t *testing.T) {
	pool := pgtest.Pool(t)
	repo := identitydb.NewUserRepository(pool)
	aluno := roleID(t, pool, "aluno")

	id := insert(t, repo, domain.User{Username: "ana", Email: "ana@x.com", RA: ptr("RA1"), Role: aluno})
	u, err := repo.UserByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if u.Username != "ana" || u.Role != aluno || *u.RA != "RA1" || u.PhoneNumber != nil ||
		u.PasswordHash != nil || u.TokenVersion != 1 || u.FirstLoginAt != nil {
		t.Fatalf("user %+v", u)
	}
	if _, err := repo.UserByUsername(ctx, "ANA"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("username lookup must be exact: %v", err)
	}
	if got, err := repo.UserByEmail(ctx, "ana@x.com"); err != nil || got.ID != id {
		t.Fatalf("by email: %v", err)
	}

	// Duplicates → conflict.
	if _, err := repo.InsertUser(ctx, domain.User{Username: "ana", Email: "other@x.com", Role: aluno}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("dup username: %v", err)
	}

	admin := roleID(t, pool, "admin")
	u.Username, u.Email, u.PhoneNumber, u.RA, u.Role = "ana2", "ana2@x.com", ptr("119"), nil, admin
	if err := repo.UpdateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	got, _ := repo.UserByID(ctx, id)
	if got.Username != "ana2" || got.Role != admin || got.RA != nil || *got.PhoneNumber != "119" {
		t.Fatalf("updated %+v", got)
	}
	if err := repo.UpdateUser(ctx, domain.User{ID: 9999, Role: admin}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("update missing: %v", err)
	}

	// Session columns.
	if err := repo.IncrementTokenVersion(ctx, id); err != nil {
		t.Fatal(err)
	}
	first := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	_ = repo.SetFirstLoginAt(ctx, id, first)
	_ = repo.SetFirstLoginAt(ctx, id, first.Add(time.Hour))
	_ = repo.UpdatePasswordHash(ctx, id, "$2a$12$hash")
	got, _ = repo.UserByID(ctx, id)
	if got.TokenVersion != 2 || !got.FirstLoginAt.Equal(first) || *got.PasswordHash != "$2a$12$hash" {
		t.Fatalf("session columns %+v", got)
	}
	if v, _ := repo.TokenVersion(ctx, id); v != 2 {
		t.Fatalf("token version %d", v)
	}

	if err := repo.DeleteUser(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteUser(ctx, id); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestDeleteDocumentRecipientIsConflict(t *testing.T) {
	pool := pgtest.Pool(t)
	repo := identitydb.NewUserRepository(pool)
	admin := roleID(t, pool, "admin")
	owner := insert(t, repo, domain.User{Username: "owner", Email: "o@x.com", Role: admin})
	recipient := insert(t, repo, domain.User{Username: "rec", Email: "r@x.com", Role: admin})

	var docID int
	if err := pool.QueryRow(ctx, `
		INSERT INTO documents (user_id, file_name, file_size, bucket_url)
		VALUES ($1, 'a.pdf', 1, 'k') RETURNING id`, owner).Scan(&docID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO document_recipients (document_id, recipient_id) VALUES ($1, $2)`,
		docID, recipient); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteUser(ctx, recipient); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("got %v", err)
	}
	// The owner's documents cascade.
	if err := repo.DeleteUser(ctx, owner); err != nil {
		t.Fatalf("owner delete: %v", err)
	}
}

func TestSearch(t *testing.T) {
	pool := pgtest.Pool(t)
	repo := identitydb.NewUserRepository(pool)
	aluno, prof := roleID(t, pool, "aluno"), roleID(t, pool, "professor")
	insert(t, repo, domain.User{Username: "maria", Email: "maria@uni.br", RA: ptr("2024001"), Role: aluno})
	insert(t, repo, domain.User{Username: "joao", Email: "joao@uni.br", PhoneNumber: ptr("11988887777"), Role: aluno})
	insert(t, repo, domain.User{Username: "carla", Email: "carla@uni.br", Role: prof})

	names := func(us []domain.User) []string {
		out := []string{}
		for _, u := range us {
			out = append(out, u.Username)
		}
		return out
	}
	tests := []struct {
		name     string
		students bool
		q        domain.UserQuery
		want     []string
		total    int64
	}{
		{"all", false, domain.UserQuery{Size: 10}, []string{"maria", "joao", "carla"}, 3},
		{"blank search", false, domain.UserQuery{Search: "  ", Size: 10}, []string{"maria", "joao", "carla"}, 3},
		{"email ilike", false, domain.UserQuery{Search: "MARIA@", Size: 10}, []string{"maria"}, 1},
		{"phone", false, domain.UserQuery{Search: "8888", Size: 10}, []string{"joao"}, 1},
		{"role name", false, domain.UserQuery{Search: "profes", Size: 10}, []string{"carla"}, 1},
		{"username is not searched", false, domain.UserQuery{Search: "joao", Size: 10}, []string{"joao"}, 1}, // via email
		{"ra is not searched", false, domain.UserQuery{Search: "2024001", Size: 10}, []string{}, 0},
		{"wildcards unescaped", false, domain.UserQuery{Search: "_ar", Size: 10}, []string{"maria", "carla"}, 2},
		{"paging", false, domain.UserQuery{Page: 1, Size: 2}, []string{"carla"}, 3},
		{"students only alunos", true, domain.UserQuery{Size: 20}, []string{"maria", "joao"}, 2},
		{"students by ra", true, domain.UserQuery{Search: "2024", Size: 20}, []string{"maria"}, 1},
		{"students by username", true, domain.UserQuery{Search: "JOA", Size: 20}, []string{"joao"}, 1},
		{"students not by phone", true, domain.UserQuery{Search: "8888", Size: 20}, []string{}, 0},
		{"students exclude professor", true, domain.UserQuery{Search: "carla", Size: 20}, []string{}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			list := repo.ListUsers
			if tt.students {
				list = repo.ListStudents
			}
			us, total, err := list(ctx, tt.q)
			if err != nil {
				t.Fatal(err)
			}
			got := names(us)
			if total != tt.total || len(got) != len(tt.want) {
				t.Fatalf("got %v (%d), want %v (%d)", got, total, tt.want, tt.total)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("got %v want %v", got, tt.want)
				}
			}
		})
	}
}

func TestResetTokens(t *testing.T) {
	pool := pgtest.Pool(t)
	users := identitydb.NewUserRepository(pool)
	repo := identitydb.NewResetTokenRepository(pool)
	uid := insert(t, users, domain.User{Username: "ana", Email: "ana@x.com", Role: roleID(t, pool, "aluno")})
	exp := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)

	for _, h := range []string{domain.HashResetToken("a"), domain.HashResetToken("b")} {
		if err := repo.CreateResetToken(ctx, domain.PasswordResetToken{UserID: uid, TokenHash: h, ExpiresAt: exp}); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.CreateResetToken(ctx, domain.PasswordResetToken{UserID: uid, TokenHash: domain.HashResetToken("a"), ExpiresAt: exp}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("dup hash: %v", err)
	}

	tok, err := repo.ResetTokenByHash(ctx, domain.HashResetToken("a"))
	if err != nil || tok.UserID != uid || !tok.ExpiresAt.Equal(exp) || tok.UsedAt != nil {
		t.Fatalf("%+v %v", tok, err)
	}
	if _, err := repo.ResetTokenByHash(ctx, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}

	at := exp.Add(-time.Hour)
	if err := repo.MarkResetTokenUsed(ctx, tok.ID, at); err != nil {
		t.Fatal(err)
	}
	later := at.Add(time.Minute)
	if err := repo.InvalidateUnusedResetTokens(ctx, uid, later); err != nil {
		t.Fatal(err)
	}
	a, _ := repo.ResetTokenByHash(ctx, domain.HashResetToken("a"))
	b, _ := repo.ResetTokenByHash(ctx, domain.HashResetToken("b"))
	if !a.UsedAt.Equal(at) || b.UsedAt == nil || !b.UsedAt.Equal(later) {
		t.Fatalf("a %+v b %+v", a.UsedAt, b.UsedAt)
	}

	// Tokens cascade with the user.
	_ = users.DeleteUser(ctx, uid)
	if _, err := repo.ResetTokenByHash(ctx, domain.HashResetToken("b")); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("cascade: %v", err)
	}
}

func TestRepositoriesJoinTransactions(t *testing.T) {
	pool := pgtest.Pool(t)
	repo := identitydb.NewUserRepository(pool)
	aluno := roleID(t, pool, "aluno")
	sentinel := errors.New("rollback")
	err := postgres.NewTxManager(pool).WithinTx(ctx, func(ctx context.Context) error {
		if _, err := repo.InsertUser(ctx, domain.User{Username: "ghost", Email: "g@x.com", Role: aluno}); err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	if _, err := repo.UserByUsername(ctx, "ghost"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("insert not rolled back: %v", err)
	}
}

func TestRoles(t *testing.T) {
	pool := pgtest.Pool(t)
	repo := identitydb.NewRoleRepository(pool)
	admin, err := repo.RoleByName(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if r, err := repo.RoleByID(ctx, admin.ID); err != nil || r != admin {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := repo.RoleByID(ctx, 9999); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := repo.RoleByName(ctx, "Admin"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("name lookup must be exact")
	}
}

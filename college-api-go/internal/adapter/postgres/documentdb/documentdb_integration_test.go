//go:build integration

package documentdb_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"mural-uni.local/college-api-go/internal/adapter/postgres"
	"mural-uni.local/college-api-go/internal/adapter/postgres/documentdb"
	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/testsupport/pgtest"
)

func addUser(t *testing.T, pool *pgxpool.Pool, username, role string) int {
	t.Helper()
	var id int
	err := pool.QueryRow(context.Background(), `
		INSERT INTO users (username, email, role_id)
		VALUES ($1::text, $1::text || '@x.test', (SELECT id FROM roles WHERE name = $2)) RETURNING id`,
		username, role).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func newDoc(userID int, name string, public bool) domain.Document {
	return domain.Document{UserID: userID, FileName: name, FileSize: 3, BucketURL: "k_" + name, IsPublic: public}
}

func TestRepository(t *testing.T) {
	pool := pgtest.Pool(t)
	ctx := context.Background()
	repo := documentdb.NewRepository(pool)

	prof := addUser(t, pool, "prof", "professor")
	aluno := addUser(t, pool, "aluno", "aluno")
	other := addUser(t, pool, "aluno2", "aluno")

	u, err := repo.FindUser(ctx, aluno)
	if err != nil || u != (domain.DocumentUser{ID: aluno, Username: "aluno", Role: "aluno"}) {
		t.Fatalf("FindUser: %+v %v", u, err)
	}
	if _, err := repo.FindUser(ctx, 9999); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("FindUser missing: %v", err)
	}

	desc := "Edital"
	d1 := newDoc(prof, "a.pdf", true)
	d1.Description = &desc
	d1.KnowledgeBase = true
	id1, err := repo.CreateDocument(ctx, d1)
	if err != nil {
		t.Fatal(err)
	}
	id2, err := repo.CreateDocument(ctx, newDoc(prof, "b.pdf", true))
	if err != nil {
		t.Fatal(err)
	}
	id3, err := repo.CreateDocument(ctx, newDoc(prof, "c.pdf", false))
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.AddRecipient(ctx, id2, aluno); err != nil {
		t.Fatal(err)
	}
	if err := repo.AddRecipient(ctx, id3, other); err != nil {
		t.Fatal(err)
	}

	got, err := repo.GetDocument(ctx, id1)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != id1 || got.UserID != prof || got.Username != "prof" || got.FileName != "a.pdf" ||
		got.Description == nil || *got.Description != "Edital" || got.FileSize != 3 ||
		got.BucketURL != "k_a.pdf" || !got.KnowledgeBase || !got.IsPublic || got.Recipient != nil {
		t.Fatalf("GetDocument: %+v", got)
	}
	got, _ = repo.GetDocument(ctx, id2)
	if got.Description != nil || got.Recipient == nil || *got.Recipient != (domain.DocumentRecipient{UserID: aluno, Username: "aluno"}) {
		t.Fatalf("GetDocument with recipient: %+v", got)
	}
	if _, err := repo.GetDocument(ctx, 9999); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("GetDocument missing: %v", err)
	}

	all, err := repo.ListDocuments(ctx)
	if err != nil || len(all) != 3 || all[0].ID != id1 || all[1].Recipient == nil || all[2].Recipient.UserID != other {
		t.Fatalf("ListDocuments: %+v %v", all, err)
	}
	pub, err := repo.ListPublicDocuments(ctx)
	if err != nil || len(pub) != 2 || pub[0].ID != id1 || pub[1].ID != id2 || pub[1].Recipient != nil {
		t.Fatalf("ListPublicDocuments: %+v %v", pub, err)
	}
	mine, err := repo.ListDocumentsByRecipient(ctx, aluno)
	if err != nil || len(mine) != 1 || mine[0].ID != id2 || mine[0].Recipient.Username != "aluno" {
		t.Fatalf("ListDocumentsByRecipient: %+v %v", mine, err)
	}
	none, err := repo.ListDocumentsByRecipient(ctx, prof)
	if err != nil || none == nil || len(none) != 0 {
		t.Fatalf("ListDocumentsByRecipient empty: %+v %v", none, err)
	}

	// Integrity violations → ErrConflict (409 upstream).
	if _, err := repo.CreateDocument(ctx, newDoc(prof, "a.pdf", false)); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplicate file_name: %v", err)
	}
	if _, err := repo.CreateDocument(ctx, newDoc(prof, strings.Repeat("x", 101), false)); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("file_name too long: %v", err)
	}
	if err := repo.AddRecipient(ctx, id2, other); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("second recipient: %v", err)
	}

	// Delete cascades to recipients and embeddings.
	if _, err := pool.Exec(ctx, `
		INSERT INTO document_embedding (document_id, embedding, chunk_text, chunk_index, embedding_model)
		VALUES ($1, array_fill(0, ARRAY[768])::vector, 'x', 0, 'm')`, id2); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteDocument(ctx, id2); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM document_recipients WHERE document_id = $1)
		+ (SELECT count(*) FROM document_embedding WHERE document_id = $1)`, id2).Scan(&n)
	if n != 0 {
		t.Fatalf("cascade left %d rows", n)
	}
	if err := repo.DeleteDocument(ctx, id2); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("delete missing: %v", err)
	}
}

func TestRepositoryJoinsTransaction(t *testing.T) {
	pool := pgtest.Pool(t)
	ctx := context.Background()
	repo := documentdb.NewRepository(pool)
	prof := addUser(t, pool, "prof", "professor")

	errRollback := errors.New("rollback")
	err := postgres.NewTxManager(pool).WithinTx(ctx, func(ctx context.Context) error {
		if _, err := repo.CreateDocument(ctx, newDoc(prof, "t.pdf", false)); err != nil {
			return err
		}
		if docs, _ := repo.ListDocuments(ctx); len(docs) != 1 {
			t.Errorf("not visible inside tx: %d", len(docs))
		}
		return errRollback
	})
	if !errors.Is(err, errRollback) {
		t.Fatal(err)
	}
	if docs, _ := repo.ListDocuments(ctx); len(docs) != 0 {
		t.Fatalf("insert survived rollback: %+v", docs)
	}
}

//go:build integration

package knowledgedb_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"mural-uni.local/college-api-go/internal/adapter/postgres"
	"mural-uni.local/college-api-go/internal/adapter/postgres/knowledgedb"
	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/testsupport/pgtest"
	"mural-uni.local/college-api-go/internal/usecase/chat"
)

const model = "gemini-embedding-001"

// unit returns a 768-d unit vector pointing mostly along axis i, tilted
// towards axis j by t (0 = exactly axis i).
func unit(i, j int, t float32) []float32 {
	v := make([]float32, 768)
	v[i] = 1 - t
	v[j] = t
	var n float32
	for _, x := range v {
		n += x * x
	}
	for k := range v {
		v[k] /= sqrt(n)
	}
	return v
}

func sqrt(x float32) float32 {
	z := x
	for range 30 {
		z -= (z*z - x) / (2 * z)
	}
	return z
}

func addDoc(t *testing.T, pool *pgxpool.Pool, name string, kb, public bool) int {
	t.Helper()
	ctx := context.Background()
	var userID int
	err := pool.QueryRow(ctx, `
		INSERT INTO users (username, email, role_id)
		VALUES ($1::text, $1::text || '@x.test', (SELECT id FROM roles WHERE name = 'admin'))
		ON CONFLICT (username) DO UPDATE SET username = EXCLUDED.username RETURNING id`, "owner").Scan(&userID)
	if err != nil {
		t.Fatal(err)
	}
	var id int
	err = pool.QueryRow(ctx, `
		INSERT INTO documents (user_id, file_name, file_size, bucket_url, knowledge_base, is_public)
		VALUES ($1, $2::text, 3, 'k_' || $2::text, $3, $4) RETURNING id`, userID, name, kb, public).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestSaveAndFindSimilar(t *testing.T) {
	pool := pgtest.Pool(t)
	ctx := context.Background()
	repo := knowledgedb.NewRepository(pool)

	pub := addDoc(t, pool, "public.pdf", true, true)
	priv := addDoc(t, pool, "private.pdf", true, false)
	notKB := addDoc(t, pool, "notkb.pdf", false, true)

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(repo.SaveChunks(ctx, pub, model, []domain.EmbeddedChunk{
		{Index: 0, Text: "exact match", Vector: unit(0, 1, 0)},
		{Index: 1, Text: "close match", Vector: unit(0, 1, 0.3)},
		{Index: 2, Text: "orthogonal", Vector: unit(5, 6, 0)},
	}))
	must(repo.SaveChunks(ctx, priv, model, []domain.EmbeddedChunk{
		{Index: 0, Text: "private close", Vector: unit(0, 1, 0.1)},
	}))
	must(repo.SaveChunks(ctx, notKB, model, []domain.EmbeddedChunk{
		{Index: 0, Text: "not in kb", Vector: unit(0, 1, 0)},
	}))
	// Same direction, other model: must never be compared.
	must(repo.SaveChunks(ctx, pub, "nomic-embed-text", []domain.EmbeddedChunk{
		{Index: 0, Text: "legacy", Vector: unit(0, 1, 0)},
	}))

	q := chat.SimilarityQuery{Vector: unit(0, 1, 0), Model: model, MaxDistance: 0.7, Limit: 5}
	got, err := repo.FindSimilar(ctx, q)
	must(err)
	texts := func(cs []domain.KnowledgeChunk) []string {
		out := make([]string, len(cs))
		for i, c := range cs {
			out[i] = c.Text
		}
		return out
	}
	want := []string{"exact match", "private close", "close match"}
	if g := texts(got); len(g) != 3 || g[0] != want[0] || g[1] != want[1] || g[2] != want[2] {
		t.Fatalf("got %v", g)
	}
	if got[0].DocumentID != pub || got[0].FileName != "public.pdf" || !got[0].DocumentIsPublic || got[0].Index != 0 {
		t.Fatalf("first %+v", got[0])
	}
	if got[1].DocumentIsPublic {
		t.Fatal("private flag lost")
	}

	q.PublicOnly = true
	got, err = repo.FindSimilar(ctx, q)
	must(err)
	if g := texts(got); len(g) != 2 || g[0] != "exact match" || g[1] != "close match" {
		t.Fatalf("public only: %v", g)
	}

	q.PublicOnly, q.Limit = false, 1
	got, err = repo.FindSimilar(ctx, q)
	must(err)
	if len(got) != 1 {
		t.Fatalf("limit: %d", len(got))
	}

	q.Limit, q.MaxDistance = 10, 0.001
	got, err = repo.FindSimilar(ctx, q)
	must(err)
	if g := texts(got); len(g) != 1 || g[0] != "exact match" {
		t.Fatalf("threshold: %v", g)
	}

	q.Model, q.MaxDistance = "unknown-model", 2
	got, err = repo.FindSimilar(ctx, q)
	must(err)
	if len(got) != 0 {
		t.Fatalf("other model returned %d", len(got))
	}
}

func TestReindexQueries(t *testing.T) {
	pool := pgtest.Pool(t)
	ctx := context.Background()
	repo := knowledgedb.NewRepository(pool)

	legacy := addDoc(t, pool, "legacy.pdf", true, true)
	current := addDoc(t, pool, "current.pdf", true, false)
	empty := addDoc(t, pool, "empty.png", true, true)
	_ = addDoc(t, pool, "plain.pdf", false, false)

	v := unit(0, 1, 0)
	for _, err := range []error{
		repo.SaveChunks(ctx, legacy, "nomic-embed-text", []domain.EmbeddedChunk{{Index: 0, Text: "old", Vector: v}}),
		repo.SaveChunks(ctx, current, model, []domain.EmbeddedChunk{{Index: 0, Text: "new", Vector: v}}),
		repo.SaveChunks(ctx, current, "nomic-embed-text", []domain.EmbeddedChunk{{Index: 0, Text: "old", Vector: v}}),
		repo.SaveChunks(ctx, empty, model, nil),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}

	docs, err := repo.ListUnindexed(ctx, model)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 2 || docs[0].ID != legacy || docs[1].ID != empty || docs[0].BucketURL != "k_legacy.pdf" || docs[0].FileName != "legacy.pdf" {
		t.Fatalf("unindexed %+v", docs)
	}

	// Re-embedding in a transaction that fails leaves the old rows.
	tx := postgres.NewTxManager(pool)
	boom := errors.New("boom")
	err = tx.WithinTx(ctx, func(ctx context.Context) error {
		if err := repo.SaveChunks(ctx, legacy, model, []domain.EmbeddedChunk{{Index: 0, Text: "new", Vector: v}}); err != nil {
			return err
		}
		if err := repo.DeleteOtherModels(ctx, legacy, model); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
	count := func(doc int, m string) int {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM document_embedding WHERE document_id = $1 AND embedding_model = $2`, doc, m).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count(legacy, "nomic-embed-text") != 1 || count(legacy, model) != 0 {
		t.Fatal("rollback did not keep the legacy rows")
	}

	if err := repo.DeleteOtherModels(ctx, current, model); err != nil {
		t.Fatal(err)
	}
	if count(current, "nomic-embed-text") != 0 || count(current, model) != 1 {
		t.Fatal("DeleteOtherModels")
	}

	// Embeddings go away with their document.
	if _, err := pool.Exec(ctx, `DELETE FROM documents WHERE id = $1`, current); err != nil {
		t.Fatal(err)
	}
	if count(current, model) != 0 {
		t.Fatal("cascade")
	}
}

func TestSaveChunksForeignKeyIsConflict(t *testing.T) {
	pool := pgtest.Pool(t)
	err := knowledgedb.NewRepository(pool).SaveChunks(context.Background(), 999999, model,
		[]domain.EmbeddedChunk{{Index: 0, Text: "x", Vector: unit(0, 1, 0)}})
	if !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("got %v", err)
	}
}

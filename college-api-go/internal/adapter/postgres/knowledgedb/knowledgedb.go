// Package knowledgedb stores and searches knowledge-base chunk embeddings
// (document_embedding, pgvector) for the knowledge and chat use cases.
package knowledgedb

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/pgvector/pgvector-go"

	"mural-uni.local/college-api-go/internal/adapter/postgres"
	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/chat"
	"mural-uni.local/college-api-go/internal/usecase/knowledge"
)

var (
	_ knowledge.Store    = (*Repository)(nil)
	_ chat.ChunkSearcher = (*Repository)(nil)
)

// Repository implements the knowledge and chat ports. It resolves its
// connection with postgres.Conn, so SaveChunks joins the upload transaction.
type Repository struct{ db postgres.DB }

// NewRepository returns a Repository.
func NewRepository(db postgres.DB) *Repository { return &Repository{db: db} }

// SaveChunks inserts all chunks of a document in one statement. Vectors are
// sent in pgvector's text form and cast server-side, so no type registration
// is needed on the pool.
func (r *Repository) SaveChunks(ctx context.Context, documentID int, model string, chunks []domain.EmbeddedChunk) error {
	if len(chunks) == 0 {
		return nil
	}
	texts := make([]string, len(chunks))
	indexes := make([]int32, len(chunks))
	vectors := make([]string, len(chunks))
	for i, c := range chunks {
		texts[i] = c.Text
		indexes[i] = int32(c.Index) //nolint:gosec // chunk indexes are small
		vectors[i] = pgvector.NewVector(c.Vector).String()
	}
	_, err := postgres.Conn(ctx, r.db).Exec(ctx, `
		INSERT INTO document_embedding (document_id, chunk_text, chunk_index, embedding, embedding_model)
		SELECT $1, u.chunk_text, u.chunk_index, u.embedding::vector, $5
		FROM unnest($2::text[], $3::int[], $4::text[]) AS u(chunk_text, chunk_index, embedding)`,
		documentID, texts, indexes, vectors, model)
	return postgres.Classify(err)
}

// ListUnindexed returns knowledge-base documents with no chunk for model.
func (r *Repository) ListUnindexed(ctx context.Context, model string) ([]domain.KnowledgeDocument, error) {
	rows, err := postgres.Conn(ctx, r.db).Query(ctx, `
		SELECT d.id, d.file_name, d.bucket_url
		FROM documents d
		WHERE d.knowledge_base = true
		  AND NOT EXISTS (SELECT 1 FROM document_embedding de
		                  WHERE de.document_id = d.id AND de.embedding_model = $1)
		ORDER BY d.id`, model)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.KnowledgeDocument, error) {
		var d domain.KnowledgeDocument
		err := row.Scan(&d.ID, &d.FileName, &d.BucketURL)
		return d, err
	})
}

// DeleteOtherModels removes a document's chunks of every other model.
func (r *Repository) DeleteOtherModels(ctx context.Context, documentID int, model string) error {
	_, err := postgres.Conn(ctx, r.db).Exec(ctx,
		`DELETE FROM document_embedding WHERE document_id = $1 AND embedding_model <> $2`, documentID, model)
	return err
}

// FindSimilar is the legacy similarity query (cosine distance <=> at most the
// threshold, nearest first, LIMIT n over knowledge-base documents), further
// restricted to the active model and, for anonymous callers, to public
// documents.
func (r *Repository) FindSimilar(ctx context.Context, q chat.SimilarityQuery) ([]domain.KnowledgeChunk, error) {
	rows, err := postgres.Conn(ctx, r.db).Query(ctx, `
		SELECT d.id, d.file_name, d.is_public, de.chunk_index, de.chunk_text
		FROM document_embedding de
		JOIN documents d ON d.id = de.document_id
		WHERE d.knowledge_base = true
		  AND de.embedding_model = $2
		  AND (NOT $5::boolean OR d.is_public = true)
		  AND de.embedding <=> $1::vector <= $3
		ORDER BY de.embedding <=> $1::vector, de.id
		LIMIT $4`,
		pgvector.NewVector(q.Vector).String(), q.Model, q.MaxDistance, q.Limit, q.PublicOnly)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.KnowledgeChunk, error) {
		var c domain.KnowledgeChunk
		err := row.Scan(&c.DocumentID, &c.FileName, &c.DocumentIsPublic, &c.Index, &c.Text)
		return c, err
	})
}

// Package knowledge makes knowledge-base documents searchable: it extracts
// their text, splits it into chunks, embeds the chunks and stores them for
// the chat use case. It implements the document module's Indexer port (by
// method set; use cases never import each other) and the `api reindex`
// maintenance command.
package knowledge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"mural-uni.local/college-api-go/internal/domain"
)

// Extractor detects file types and extracts plain text (Tika's job in Java).
type Extractor interface {
	Detect(content []byte, fileName string) string
	Extract(content []byte, contentType string) (string, error)
}

// Embedder turns texts into vectors, in order, one per text.
type Embedder interface {
	Embed(ctx context.Context, texts []string, task domain.EmbeddingTask) ([][]float32, error)
}

// Store persists chunk embeddings (document_embedding).
type Store interface {
	// SaveChunks inserts the chunks of a document, tagged with model.
	SaveChunks(ctx context.Context, documentID int, model string, chunks []domain.EmbeddedChunk) error
	// ListUnindexed returns the knowledge-base documents that have no chunk
	// embedded with model.
	ListUnindexed(ctx context.Context, model string) ([]domain.KnowledgeDocument, error)
	// DeleteOtherModels removes a document's chunks embedded with any model
	// other than model.
	DeleteOtherModels(ctx context.Context, documentID int, model string) error
}

// FileReader reads a stored document file. Implemented by the documents
// module's storage (infrastructure/storage.Local).
type FileReader interface {
	ReadAll(ctx context.Context, bucketURL string) ([]byte, error)
}

// TxRunner runs fn in one database transaction.
type TxRunner interface {
	WithinTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// ErrDisabled is returned by Reindex when no embedding provider is configured.
var ErrDisabled = errors.New("embeddings are disabled (EMBEDDING_PROVIDER=none or no API key)")

// Config selects the active embedding model.
type Config struct {
	// Model is stored in document_embedding.embedding_model; chat only
	// compares vectors of the same model.
	Model string
	// Enabled is false when no embedding provider is configured.
	Enabled bool
}

// Service indexes documents.
type Service struct {
	cfg      Config
	extract  Extractor
	split    *Splitter
	embedder Embedder
	store    Store
	tx       TxRunner
}

// NewService builds the service. embedder may be nil when cfg.Enabled is false.
func NewService(cfg Config, extract Extractor, split *Splitter, embedder Embedder, store Store, tx TxRunner) *Service {
	return &Service{cfg: cfg, extract: extract, split: split, embedder: embedder, store: store, tx: tx}
}

// Enabled reports whether knowledge-base uploads get embeddings (the legacy
// OLLAMA_ENABLED switch).
func (s *Service) Enabled() bool { return s.cfg.Enabled && s.embedder != nil }

// Index extracts, splits, embeds and stores a document's chunks. It runs in
// the caller's transaction (the upload), so any error aborts the upload, as
// in Java. Text that extracts to nothing stores no chunks and succeeds.
func (s *Service) Index(ctx context.Context, documentID int, fileName, contentType string, content []byte) error {
	if !s.Enabled() {
		slog.Warn("embedding skipped: embedding service unavailable", "document", documentID)
		return nil
	}
	_, err := s.index(ctx, documentID, fileName, contentType, content)
	return err
}

func (s *Service) index(ctx context.Context, documentID int, fileName, contentType string, content []byte) (int, error) {
	text, err := s.extract.Extract(content, contentType)
	if err != nil {
		return 0, fmt.Errorf("failed to extract text from document: %w", err)
	}
	slog.Info("extracted text", "document", documentID, "file", fileName, "chars", domain.JavaLength(text))
	if domain.IsJavaBlank(text) {
		slog.Warn("text extraction produced no content: no embeddings stored", "document", documentID, "file", fileName)
		return 0, nil
	}
	chunks := s.split.Split(text)
	if len(chunks) == 0 {
		return 0, nil
	}
	vectors, err := s.embedder.Embed(ctx, chunks, domain.EmbeddingTaskDocument)
	if err != nil {
		return 0, fmt.Errorf("embed document %d: %w", documentID, err)
	}
	if len(vectors) != len(chunks) {
		return 0, fmt.Errorf("embed document %d: got %d vectors for %d chunks", documentID, len(vectors), len(chunks))
	}
	embedded := make([]domain.EmbeddedChunk, len(chunks))
	for i, c := range chunks {
		embedded[i] = domain.EmbeddedChunk{Index: i, Text: c, Vector: vectors[i]}
	}
	if err := s.store.SaveChunks(ctx, documentID, s.cfg.Model, embedded); err != nil {
		return 0, err
	}
	slog.Info("saved embeddings", "document", documentID, "chunks", len(embedded), "model", s.cfg.Model)
	return len(embedded), nil
}

// ReindexReport summarizes a Reindex run.
type ReindexReport struct {
	Documents int // knowledge-base documents missing chunks for the active model
	Indexed   int // documents re-embedded successfully
	Chunks    int // chunks stored
	Failed    int // documents left unchanged because of an error
}

// Reindex re-embeds, with the active model, every knowledge-base document
// that has no chunk for it (after a model switch, legacy 'nomic-embed-text'
// rows are unusable). The stored file is re-read, its type re-detected and
// its text re-extracted. Each document is processed in its own transaction:
// the new chunks are stored and the chunks of other models deleted together,
// so a failure leaves that document exactly as it was. Failures are logged
// and counted; the run continues and returns an error at the end.
func (s *Service) Reindex(ctx context.Context, files FileReader) (ReindexReport, error) {
	var rep ReindexReport
	if !s.Enabled() {
		return rep, ErrDisabled
	}
	docs, err := s.store.ListUnindexed(ctx, s.cfg.Model)
	if err != nil {
		return rep, err
	}
	rep.Documents = len(docs)
	slog.Info("reindex started", "model", s.cfg.Model, "documents", len(docs))
	var errs []error
	for _, d := range docs {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		n, err := s.reindexOne(ctx, files, d)
		if err != nil {
			rep.Failed++
			slog.Error("reindex failed", "document", d.ID, "file", d.FileName, "err", err)
			errs = append(errs, fmt.Errorf("document %d: %w", d.ID, err))
			continue
		}
		rep.Indexed++
		rep.Chunks += n
	}
	slog.Info("reindex finished", "model", s.cfg.Model, "indexed", rep.Indexed, "chunks", rep.Chunks, "failed", rep.Failed)
	return rep, errors.Join(errs...)
}

func (s *Service) reindexOne(ctx context.Context, files FileReader, d domain.KnowledgeDocument) (int, error) {
	content, err := files.ReadAll(ctx, d.BucketURL)
	if err != nil {
		return 0, fmt.Errorf("read stored file: %w", err)
	}
	contentType := s.extract.Detect(content, d.FileName)
	var n int
	err = s.tx.WithinTx(ctx, func(ctx context.Context) error {
		var err error
		if n, err = s.index(ctx, d.ID, d.FileName, contentType, content); err != nil {
			return err
		}
		return s.store.DeleteOtherModels(ctx, d.ID, s.cfg.Model)
	})
	return n, err
}

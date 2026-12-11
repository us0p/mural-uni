// Package chat answers questions from the knowledge base by vector
// similarity (retrieval only: no text generation), like the legacy
// ChatService.
package chat

import (
	"context"
	"errors"
	"log/slog"

	"mural-uni.local/college-api-go/internal/domain"
)

// Embedder turns texts into vectors, in order, one per text.
type Embedder interface {
	Embed(ctx context.Context, texts []string, task domain.EmbeddingTask) ([][]float32, error)
}

// SimilarityQuery selects the chunks closest to a question.
type SimilarityQuery struct {
	Vector []float32
	// Model restricts the search to vectors produced by the same model:
	// vectors of different models are not comparable.
	Model string
	// MaxDistance is the cosine distance (pgvector <=>) threshold, inclusive.
	MaxDistance float64
	Limit       int
	// PublicOnly restricts the search to documents with is_public = true.
	PublicOnly bool
}

// ChunkSearcher finds knowledge-base chunks, most similar first.
type ChunkSearcher interface {
	FindSimilar(ctx context.Context, q SimilarityQuery) ([]domain.KnowledgeChunk, error)
}

// ErrUnavailable is returned when no embedding provider is configured. Java
// threw UnsupportedOperationException from its no-op adapter, which became a
// generic 500; the handler keeps that (it is not mapped to a 4xx).
var ErrUnavailable = errors.New("embedding is unavailable: no embedding provider is configured on this server")

// Config holds the retrieval settings.
type Config struct {
	Model               string
	SimilarityThreshold float64 // CHAT_SIMILARITY_THRESHOLD
}

// Service answers chat questions.
type Service struct {
	cfg      Config
	embedder Embedder // nil when embeddings are disabled
	chunks   ChunkSearcher
}

// NewService builds the service; embedder is nil when embeddings are disabled.
func NewService(cfg Config, embedder Embedder, chunks ChunkSearcher) *Service {
	return &Service{cfg: cfg, embedder: embedder, chunks: chunks}
}

// Ask validates the request, embeds the question and returns the matching
// chunks.
//
// Anonymous callers (principal == nil) only get chunks of public documents.
// Java searched every knowledge-base document for everyone, so the public
// /api/chat leaked text from non-public documents (PLAN.md §6). Fixing it
// changes no field of the API: anonymous callers simply get fewer matches.
// Authenticated callers keep the legacy behavior (all knowledge-base
// documents).
func (s *Service) Ask(ctx context.Context, principal *domain.Principal, question string, contextChunks *int) (domain.ChatAnswer, error) {
	q, err := domain.NewChatQuestion(question, contextChunks)
	if err != nil {
		return domain.ChatAnswer{}, err
	}
	if s.embedder == nil {
		return domain.ChatAnswer{}, ErrUnavailable
	}
	vectors, err := s.embedder.Embed(ctx, []string{q.Text}, domain.EmbeddingTaskQuery)
	if err != nil {
		return domain.ChatAnswer{}, err
	}
	if len(vectors) != 1 {
		return domain.ChatAnswer{}, errors.New("embedder returned no vector for the question")
	}
	found, err := s.chunks.FindSimilar(ctx, SimilarityQuery{
		Vector:      vectors[0],
		Model:       s.cfg.Model,
		MaxDistance: s.cfg.SimilarityThreshold,
		Limit:       q.ContextChunks,
		PublicOnly:  principal == nil,
	})
	if err != nil {
		return domain.ChatAnswer{}, err
	}
	// The question itself is not logged (it may contain personal data).
	slog.Info("chat retrieval", "chunks", len(found), "threshold", s.cfg.SimilarityThreshold, "anonymous", principal == nil)
	return domain.NewChatAnswer(found), nil
}

package main

import (
	"context"
	"log/slog"

	"github.com/danielgtaylor/huma/v2"

	"mural-uni.local/college-api-go/internal/adapter/postgres/knowledgedb"
	"mural-uni.local/college-api-go/internal/adapter/rest/handler/chatapi"
	"mural-uni.local/college-api-go/internal/infrastructure/embedding/gemini"
	"mural-uni.local/college-api-go/internal/infrastructure/extract"
	"mural-uni.local/college-api-go/internal/infrastructure/storage"
	"mural-uni.local/college-api-go/internal/usecase/chat"
	"mural-uni.local/college-api-go/internal/usecase/document"
	"mural-uni.local/college-api-go/internal/usecase/knowledge"
)

// The knowledge module implements the documents module's ports by method set.
var (
	_ document.FileTypeDetector = (*extract.Extractor)(nil)
	_ document.Indexer          = (*knowledge.Service)(nil)
	_ knowledge.Extractor       = (*extract.Extractor)(nil)
	_ knowledge.Embedder        = (*gemini.Client)(nil)
	_ chat.Embedder             = (*gemini.Client)(nil)
	_ knowledge.FileReader      = (*storage.Local)(nil)
)

// wireKnowledge wires text extraction, embeddings (Gemini), indexing, chat
// and the `api reindex` command. It sets a.detector, a.indexer and a.reindex.
// Owned by the knowledge module.
func wireKnowledge(_ context.Context, a *app) error {
	extractor := extract.New()
	splitter, err := knowledge.NewSplitter(knowledge.DefaultChunkSize, knowledge.DefaultChunkOverlap)
	if err != nil {
		return err
	}

	// A nil *gemini.Client must not become a non-nil interface value.
	var docEmbedder knowledge.Embedder
	var chatEmbedder chat.Embedder
	enabled := a.cfg.EmbeddingProvider == "gemini"
	if enabled {
		client, err := gemini.New(gemini.Config{
			BaseURL:    a.cfg.GeminiBaseURL,
			APIKey:     a.cfg.GeminiAPIKey,
			Model:      a.cfg.EmbeddingModel,
			Dimensions: a.cfg.EmbeddingDimensions,
		})
		if err != nil {
			return err
		}
		docEmbedder, chatEmbedder = client, client
	} else {
		slog.Warn("embeddings disabled: knowledge-base uploads are stored without embeddings and /api/chat fails",
			"provider", a.cfg.EmbeddingProvider)
	}

	repo := knowledgedb.NewRepository(a.pool)
	indexer := knowledge.NewService(
		knowledge.Config{Model: a.cfg.EmbeddingModel, Enabled: enabled},
		extractor, splitter, docEmbedder, repo, a.tx)
	chatService := chat.NewService(
		chat.Config{Model: a.cfg.EmbeddingModel, SimilarityThreshold: a.cfg.ChatSimilarityThreshold},
		chatEmbedder, repo)

	a.detector = extractor
	a.indexer = indexer
	a.reindex = func(ctx context.Context) error {
		files, err := storage.NewLocal(a.cfg.StoragePath)
		if err != nil {
			return err
		}
		defer func() { _ = files.Close() }()
		rep, err := indexer.Reindex(ctx, files)
		slog.Info("reindex report", "documents", rep.Documents, "indexed", rep.Indexed,
			"chunks", rep.Chunks, "failed", rep.Failed)
		return err
	}
	a.routes = append(a.routes, func(api huma.API) { chatapi.Register(api, chatService) })
	return nil
}

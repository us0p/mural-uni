package main

import (
	"context"
	"log/slog"

	"github.com/danielgtaylor/huma/v2"

	"mural-uni.local/college-api-go/internal/adapter/postgres/documentdb"
	"mural-uni.local/college-api-go/internal/adapter/rest/handler/documentapi"
	"mural-uni.local/college-api-go/internal/infrastructure/storage"
	"mural-uni.local/college-api-go/internal/usecase/document"
)

// wireDocuments wires document upload, listing, download and deletion. It
// consumes a.indexer and a.detector. Owned by the documents module.
func wireDocuments(_ context.Context, a *app) error {
	files, err := storage.NewLocal(a.cfg.StoragePath)
	if err != nil {
		return err
	}
	detector, indexer := a.detector, a.indexer
	if detector == nil {
		slog.Warn("no file-type detector wired: every upload will be rejected as application/octet-stream")
		detector = octetStreamDetector{}
	}
	if indexer == nil {
		slog.Warn("no indexer wired: knowledge-base uploads are stored without embeddings")
		indexer = disabledIndexer{}
	}
	svc := document.NewService(documentdb.NewRepository(a.pool), files, detector, indexer, a.tx)
	a.routes = append(a.routes, func(api huma.API) { documentapi.Register(api, svc) })
	return nil
}

// octetStreamDetector is the fallback when the knowledge module provides no
// detector.
type octetStreamDetector struct{}

func (octetStreamDetector) Detect([]byte, string) string { return "application/octet-stream" }

// disabledIndexer behaves like OLLAMA_ENABLED=false.
type disabledIndexer struct{}

func (disabledIndexer) Enabled() bool { return false }

func (disabledIndexer) Index(context.Context, int, string, string, []byte) error { return nil }

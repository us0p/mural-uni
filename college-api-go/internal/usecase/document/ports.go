// Package document holds the document use cases (upload, list, download,
// delete, recipients). This file is the CONTRACT with the knowledge module
// (text extraction + embeddings), which implements these ports in
// internal/usecase/knowledge and internal/infrastructure/extract; the
// composition root (cmd/api) connects them. Change it only together.
package document

import "context"

// AllowedContentTypes is the upload allow-list (the Java controller's
// ALLOWED_CONTENT_TYPES). Note: .pptx is allowed, legacy .ppt is not.
var AllowedContentTypes = map[string]bool{
	"application/pdf": true,
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   true,
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         true,
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": true,
	"application/msword":       true,
	"application/vnd.ms-excel": true,
	"text/plain":               true,
	"image/png":                true,
	"image/jpeg":               true,
}

// FileTypeDetector sniffs the real media type of an upload from its bytes,
// using the file name only as a hint (Tika.detect(bytes, name) semantics).
// It returns a bare media type without parameters, e.g. "text/plain".
type FileTypeDetector interface {
	Detect(content []byte, fileName string) string
}

// Indexer makes a knowledge-base document searchable by chat: extract text,
// split into chunks, embed, store. It is called inside the upload
// transaction (ctx carries it), so an error aborts the whole upload and the
// stored file is removed, as in Java.
//
// When Enabled() is false (no embedding provider configured) the upload
// succeeds without embeddings, like OLLAMA_ENABLED=false in Java.
// Embeddings are deleted by the database (ON DELETE CASCADE) when the
// document row is deleted.
type Indexer interface {
	Enabled() bool
	Index(ctx context.Context, documentID int, fileName, contentType string, content []byte) error
}

// TxRunner runs fn in one database transaction (postgres.TxManager).
type TxRunner interface {
	WithinTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// Package storage keeps document contents on the local filesystem, under one
// directory (DOCUMENTS_STORAGE_PATH), the same layout the Java
// LocalDocumentStorageAdapter used: one file per document named
// "<uuid>_<file name>", whose name is stored as documents.bucket_url.
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/google/uuid"

	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/document"
)

var _ document.Storage = (*Local)(nil)

// ErrInvalidKey is returned for a key that is not a plain file name.
var ErrInvalidKey = errors.New("storage: invalid key")

const (
	dirPerm  = 0o750
	filePerm = 0o640
)

// Local stores files in one directory. Every access goes through an os.Root,
// and keys must be bare file names, so nothing outside the directory can be
// read, written or deleted.
type Local struct {
	root *os.Root
}

// NewLocal creates dir (0750) if needed and opens it.
func NewLocal(dir string) (*Local, error) {
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return nil, fmt.Errorf("create document storage directory %s: %w", dir, err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open document storage directory %s: %w", dir, err)
	}
	return &Local{root: root}, nil
}

// Close releases the directory handle.
func (l *Local) Close() error { return l.root.Close() }

// Save writes content under "<uuid>_<fileName>" and returns that key, which
// is also the bucket_url (as in Java).
func (l *Local) Save(_ context.Context, fileName string, content []byte) (string, error) {
	key := uuid.NewString() + "_" + fileName
	if err := validKey(key); err != nil {
		return "", err
	}
	f, err := l.root.OpenFile(key, os.O_WRONLY|os.O_CREATE|os.O_EXCL, filePerm)
	if err != nil {
		return "", fmt.Errorf("write document %s: %w", key, err)
	}
	if _, err := f.Write(content); err != nil {
		_ = f.Close()
		_ = l.root.Remove(key)
		return "", fmt.Errorf("write document %s: %w", key, err)
	}
	if err := f.Close(); err != nil {
		_ = l.root.Remove(key)
		return "", fmt.Errorf("write document %s: %w", key, err)
	}
	return key, nil
}

// Open returns the stored file and its size, for streaming.
func (l *Local) Open(_ context.Context, bucketURL string) (io.ReadSeekCloser, int64, error) {
	key, err := keyOf(bucketURL)
	if err != nil {
		return nil, 0, err
	}
	f, err := l.root.Open(key)
	if err != nil {
		return nil, 0, fmt.Errorf("read document %s: %w", key, err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, fmt.Errorf("read document %s: %w", key, err)
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, 0, fmt.Errorf("read document %s: %w", key, ErrInvalidKey)
	}
	return f, info.Size(), nil
}

// ReadAll returns the whole stored file (used by re-indexing).
func (l *Local) ReadAll(ctx context.Context, bucketURL string) ([]byte, error) {
	f, _, err := l.Open(ctx, bucketURL)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(f)
}

// Delete removes the stored file. A missing file counts as deleted.
func (l *Local) Delete(_ context.Context, bucketURL string) error {
	key, err := keyOf(bucketURL)
	if err != nil {
		return err
	}
	if err := l.root.Remove(key); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("delete document %s: %w", key, err)
	}
	return nil
}

func keyOf(bucketURL string) (string, error) {
	key := domain.StorageKey(bucketURL)
	return key, validKey(key)
}

// validKey accepts only a plain file name in the storage directory.
func validKey(key string) error {
	if key == "" || key == "." || key == ".." ||
		strings.ContainsAny(key, "/\\\x00") {
		return fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	return nil
}

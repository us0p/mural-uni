package storage_test

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"mural-uni.local/college-api-go/internal/infrastructure/storage"
)

func newLocal(t *testing.T) (*storage.Local, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "docs", "nested")
	l, err := storage.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l, dir
}

func TestCreatesDirectoryWithRestrictedMode(t *testing.T) {
	_, dir := newLocal(t)
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm&^0o750 != 0 {
		t.Fatalf("dir perm %o", perm)
	}
}

func TestSaveOpenReadAllDelete(t *testing.T) {
	l, dir := newLocal(t)
	ctx := context.Background()

	key, err := l.Save(ctx, "relatório final.pdf", []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}_relatório final\.pdf$`).MatchString(key) {
		t.Fatalf("key %q", key)
	}
	info, err := os.Stat(filepath.Join(dir, key))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm&^0o640 != 0 {
		t.Fatalf("file perm %o", perm)
	}

	f, size, err := l.Open(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(f)
	_ = f.Close()
	if size != 5 || string(body) != "hello" {
		t.Fatalf("open: %d %q", size, body)
	}

	// Legacy S3-style bucket URLs resolve to their last path segment.
	all, err := l.ReadAll(ctx, "https://bucket.s3.amazonaws.com/documents/"+key)
	if err != nil || string(all) != "hello" {
		t.Fatalf("readall: %q %v", all, err)
	}

	if err := l.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, key)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("still there: %v", err)
	}
	// Deleting a missing file is a success (Java ignored NoSuchFileException).
	if err := l.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.Open(ctx, key); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("open missing: %v", err)
	}
}

func TestSaveKeysAreUnique(t *testing.T) {
	l, _ := newLocal(t)
	a, _ := l.Save(context.Background(), "a.txt", []byte("1"))
	b, _ := l.Save(context.Background(), "a.txt", []byte("2"))
	if a == b {
		t.Fatal("same key twice")
	}
}

func TestRejectsPathTraversal(t *testing.T) {
	l, dir := newLocal(t)
	ctx := context.Background()
	secret := filepath.Join(filepath.Dir(dir), "secret.txt")
	if err := os.WriteFile(secret, []byte("s"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	// A symlink inside the directory must not escape it either.
	if err := os.Symlink(secret, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}

	for _, url := range []string{"..", "x/..", `..\secret.txt`, "", "dir/", "a\x00b", "sub", "link"} {
		if _, _, err := l.Open(ctx, url); err == nil {
			t.Errorf("Open(%q) succeeded", url)
		}
		if _, err := l.ReadAll(ctx, url); err == nil {
			t.Errorf("ReadAll(%q) succeeded", url)
		}
	}
	for _, url := range []string{"..", `..\secret.txt`, ""} {
		if err := l.Delete(ctx, url); !errors.Is(err, storage.ErrInvalidKey) {
			t.Errorf("Delete(%q) = %v", url, err)
		}
	}
	if _, err := l.Save(ctx, `x\..\..\secret.txt`, []byte("x")); !errors.Is(err, storage.ErrInvalidKey) {
		t.Errorf("Save with backslash: %v", err)
	}
	if _, err := l.Save(ctx, "../secret.txt", []byte("x")); !errors.Is(err, storage.ErrInvalidKey) {
		t.Errorf("Save with slash: %v", err)
	}
	if b, _ := os.ReadFile(secret); string(b) != "s" { //nolint:gosec // test-controlled path
		t.Fatal("secret modified")
	}
}

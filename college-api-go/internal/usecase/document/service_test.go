package document_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/document"
)

// ---- fakes ----

type fakeRepo struct {
	docs       map[int]domain.Document
	users      map[int]domain.DocumentUser
	nextID     int
	createErr  error
	recipErr   error
	deleteErr  error
	created    []domain.Document
	recipients [][2]int
	deleted    []int
	listCalls  []string
}

func newRepo() *fakeRepo {
	return &fakeRepo{
		docs: map[int]domain.Document{},
		users: map[int]domain.DocumentUser{
			1: {ID: 1, Username: "admin", Role: domain.RoleAdmin},
			2: {ID: 2, Username: "prof", Role: domain.RoleProfessor},
			3: {ID: 3, Username: "aluno", Role: domain.RoleAluno},
		},
		nextID: 10,
	}
}

func (f *fakeRepo) ListDocuments(context.Context) ([]domain.Document, error) {
	f.listCalls = append(f.listCalls, "all")
	return []domain.Document{{ID: 1}}, nil
}

func (f *fakeRepo) ListPublicDocuments(context.Context) ([]domain.Document, error) {
	f.listCalls = append(f.listCalls, "public")
	return []domain.Document{{ID: 2}}, nil
}

func (f *fakeRepo) ListDocumentsByRecipient(_ context.Context, id int) ([]domain.Document, error) {
	f.listCalls = append(f.listCalls, "recipient")
	return []domain.Document{{ID: 3, Recipient: &domain.DocumentRecipient{UserID: id}}}, nil
}

func (f *fakeRepo) GetDocument(_ context.Context, id int) (domain.Document, error) {
	d, ok := f.docs[id]
	if !ok {
		return d, domain.ErrNotFound
	}
	return d, nil
}

func (f *fakeRepo) CreateDocument(_ context.Context, d domain.Document) (int, error) {
	if f.createErr != nil {
		return 0, f.createErr
	}
	f.nextID++
	d.ID = f.nextID
	f.created = append(f.created, d)
	return d.ID, nil
}

func (f *fakeRepo) AddRecipient(_ context.Context, docID, recipientID int) error {
	if f.recipErr != nil {
		return f.recipErr
	}
	f.recipients = append(f.recipients, [2]int{docID, recipientID})
	return nil
}

func (f *fakeRepo) DeleteDocument(_ context.Context, id int) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	f.deleted = append(f.deleted, id)
	return nil
}

func (f *fakeRepo) FindUser(_ context.Context, id int) (domain.DocumentUser, error) {
	u, ok := f.users[id]
	if !ok {
		return u, domain.ErrNotFound
	}
	return u, nil
}

type fakeStorage struct {
	files   map[string][]byte
	saveErr error
	openErr error
	delErr  error
	deleted []string
	ops     []string
}

func (s *fakeStorage) Save(_ context.Context, name string, content []byte) (string, error) {
	if s.saveErr != nil {
		return "", s.saveErr
	}
	key := "uuid_" + name
	s.files[key] = content
	s.ops = append(s.ops, "save")
	return key, nil
}

type nopCloser struct{ *bytes.Reader }

func (nopCloser) Close() error { return nil }

func (s *fakeStorage) Open(_ context.Context, url string) (io.ReadSeekCloser, int64, error) {
	if s.openErr != nil {
		return nil, 0, s.openErr
	}
	c := s.files[domain.StorageKey(url)]
	return nopCloser{bytes.NewReader(c)}, int64(len(c)), nil
}

func (s *fakeStorage) Delete(_ context.Context, url string) error {
	s.ops = append(s.ops, "delete")
	if s.delErr != nil {
		return s.delErr
	}
	s.deleted = append(s.deleted, url)
	delete(s.files, url)
	return nil
}

type fakeDetector struct {
	typ     string
	gotName string
}

func (d *fakeDetector) Detect(_ []byte, name string) string {
	d.gotName = name
	return d.typ
}

type fakeIndexer struct {
	enabled bool
	err     error
	calls   []int
	gotType string
	inTx    bool
}

func (i *fakeIndexer) Enabled() bool { return i.enabled }

func (i *fakeIndexer) Index(ctx context.Context, id int, _, contentType string, _ []byte) error {
	i.calls = append(i.calls, id)
	i.gotType = contentType
	i.inTx = ctx.Value(txKey{}) != nil
	return i.err
}

type txKey struct{}

type fakeTx struct {
	commitErr error
	runs      int
	committed bool
}

func (t *fakeTx) WithinTx(ctx context.Context, fn func(context.Context) error) error {
	t.runs++
	if err := fn(context.WithValue(ctx, txKey{}, true)); err != nil {
		return err
	}
	if t.commitErr != nil {
		return t.commitErr
	}
	t.committed = true
	return nil
}

type fixture struct {
	repo    *fakeRepo
	storage *fakeStorage
	det     *fakeDetector
	idx     *fakeIndexer
	tx      *fakeTx
	svc     *document.Service
}

func newFixture() *fixture {
	f := &fixture{
		repo:    newRepo(),
		storage: &fakeStorage{files: map[string][]byte{}},
		det:     &fakeDetector{typ: "application/pdf"},
		idx:     &fakeIndexer{enabled: true},
		tx:      &fakeTx{},
	}
	f.svc = document.NewService(f.repo, f.storage, f.det, f.idx, f.tx)
	return f
}

func ptr[T any](v T) *T { return &v }

func upload() document.Upload {
	return document.Upload{UploaderID: 2, FileName: "edital.pdf", Content: []byte("%PDF-1.4")}
}

var errBoom = errors.New("boom")

// ---- upload ----

func TestUploadStoresAndRecords(t *testing.T) {
	f := newFixture()
	u := upload()
	u.FileName = `a/b:c?.pdf`
	u.Description = ptr("desc")
	u.IsPublic = true
	doc, err := f.svc.Upload(context.Background(), u)
	if err != nil {
		t.Fatal(err)
	}
	want := domain.Document{
		ID: 11, UserID: 2, Username: "prof", FileName: "a_b_c_.pdf", Description: ptr("desc"),
		FileSize: 8, BucketURL: "uuid_a_b_c_.pdf", IsPublic: true,
	}
	if doc.ID != want.ID || doc.UserID != want.UserID || doc.Username != want.Username ||
		doc.FileName != want.FileName || *doc.Description != "desc" || doc.FileSize != want.FileSize ||
		doc.BucketURL != want.BucketURL || !doc.IsPublic || doc.KnowledgeBase || doc.Recipient != nil {
		t.Fatalf("got %+v", doc)
	}
	if f.det.gotName != "a_b_c_.pdf" {
		t.Fatalf("detector got name %q, want sanitized", f.det.gotName)
	}
	if len(f.idx.calls) != 0 {
		t.Fatal("indexer must not run without knowledgeBase")
	}
	if !f.tx.committed {
		t.Fatal("not committed")
	}
}

func TestUploadRejections(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*fixture, *document.Upload)
		check   func(error) bool
		message string
	}{
		{
			name:    "empty file",
			mutate:  func(_ *fixture, u *document.Upload) { u.Content = nil },
			message: "File must not be empty",
		},
		{
			name:    "type not allowed",
			mutate:  func(f *fixture, _ *document.Upload) { f.det.typ = "application/vnd.ms-powerpoint" },
			message: "File type not allowed: application/vnd.ms-powerpoint",
		},
		{
			name:    "uploader missing",
			mutate:  func(_ *fixture, u *document.Upload) { u.UploaderID = 99 },
			message: "User not found with id: 99",
		},
		{
			name:    "recipient missing",
			mutate:  func(_ *fixture, u *document.Upload) { u.RecipientID = ptr(42) },
			message: "User not found with id: 42",
		},
		{
			name:    "recipient not aluno",
			mutate:  func(_ *fixture, u *document.Upload) { u.RecipientID = ptr(1) },
			message: "Document can only be assigned to an aluno",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture()
			u := upload()
			tt.mutate(f, &u)
			_, err := f.svc.Upload(context.Background(), u)
			if err == nil || err.Error() != tt.message {
				t.Fatalf("got %v, want %q", err, tt.message)
			}
			if len(f.storage.ops) != 0 || len(f.repo.created) != 0 {
				t.Fatalf("nothing should be stored: %v %v", f.storage.ops, f.repo.created)
			}
		})
	}
}

func TestUploadErrorKinds(t *testing.T) {
	f := newFixture()
	u := upload()
	u.Content = nil
	_, err := f.svc.Upload(context.Background(), u)
	var inv *domain.InvalidDocumentError
	if !errors.As(err, &inv) {
		t.Fatalf("empty: %T", err)
	}
	u = upload()
	u.RecipientID = ptr(2)
	_, err = f.svc.Upload(context.Background(), u)
	var fb *domain.ForbiddenError
	if !errors.As(err, &fb) {
		t.Fatalf("non-aluno recipient: %T", err)
	}
	u.RecipientID = ptr(77)
	_, err = f.svc.Upload(context.Background(), u)
	var nf *domain.NotFoundError
	if !errors.As(err, &nf) || nf.Resource != "User" || nf.ID != 77 {
		t.Fatalf("missing recipient: %v", err)
	}
}

func TestUploadEveryAllowedType(t *testing.T) {
	for typ := range document.AllowedContentTypes {
		f := newFixture()
		f.det.typ = typ
		if _, err := f.svc.Upload(context.Background(), upload()); err != nil {
			t.Errorf("%s: %v", typ, err)
		}
	}
}

func TestUploadRecipientForcesKnowledgeBaseOff(t *testing.T) {
	f := newFixture()
	u := upload()
	u.KnowledgeBase = true
	u.RecipientID = ptr(3)
	doc, err := f.svc.Upload(context.Background(), u)
	if err != nil {
		t.Fatal(err)
	}
	if doc.KnowledgeBase || f.repo.created[0].KnowledgeBase {
		t.Fatal("knowledgeBase must be forced to false")
	}
	if doc.Recipient == nil || *doc.Recipient != (domain.DocumentRecipient{UserID: 3, Username: "aluno"}) {
		t.Fatalf("recipient %+v", doc.Recipient)
	}
	if !slices.Equal(f.repo.recipients, [][2]int{{11, 3}}) {
		t.Fatalf("recipients %v", f.repo.recipients)
	}
	if len(f.idx.calls) != 0 {
		t.Fatal("indexer must not run")
	}
}

func TestUploadKnowledgeBaseIndexesInTx(t *testing.T) {
	f := newFixture()
	f.det.typ = "text/plain"
	u := upload()
	u.KnowledgeBase = true
	doc, err := f.svc.Upload(context.Background(), u)
	if err != nil {
		t.Fatal(err)
	}
	if !doc.KnowledgeBase || !slices.Equal(f.idx.calls, []int{doc.ID}) || f.idx.gotType != "text/plain" || !f.idx.inTx {
		t.Fatalf("doc %+v idx %+v", doc, f.idx)
	}
	if f.tx.runs != 1 {
		t.Fatalf("tx runs %d", f.tx.runs)
	}
}

func TestUploadKnowledgeBaseIndexerDisabled(t *testing.T) {
	f := newFixture()
	f.idx.enabled = false
	u := upload()
	u.KnowledgeBase = true
	doc, err := f.svc.Upload(context.Background(), u)
	if err != nil {
		t.Fatal(err)
	}
	if !doc.KnowledgeBase || len(f.idx.calls) != 0 {
		t.Fatalf("doc %+v calls %v", doc, f.idx.calls)
	}
}

func TestUploadFailureRemovesStoredFile(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*fixture, *document.Upload)
	}{
		{"insert fails", func(f *fixture, _ *document.Upload) { f.repo.createErr = domain.ErrConflict }},
		{"recipient insert fails", func(f *fixture, u *document.Upload) {
			f.repo.recipErr = errBoom
			u.RecipientID = ptr(3)
		}},
		{"indexing fails", func(f *fixture, u *document.Upload) {
			f.idx.err = errBoom
			u.KnowledgeBase = true
		}},
		{"commit fails", func(f *fixture, _ *document.Upload) { f.tx.commitErr = errBoom }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture()
			u := upload()
			tt.mutate(f, &u)
			if _, err := f.svc.Upload(context.Background(), u); err == nil {
				t.Fatal("expected error")
			}
			if !slices.Equal(f.storage.deleted, []string{"uuid_edital.pdf"}) {
				t.Fatalf("stored file not removed: %v", f.storage.deleted)
			}
		})
	}
}

func TestUploadConflictKeepsKindWhenCleanupFails(t *testing.T) {
	f := newFixture()
	f.repo.createErr = domain.ErrConflict
	f.storage.delErr = errBoom
	_, err := f.svc.Upload(context.Background(), upload())
	if !errors.Is(err, domain.ErrConflict) || !errors.Is(err, errBoom) {
		t.Fatalf("got %v", err)
	}
}

func TestUploadStorageFailure(t *testing.T) {
	f := newFixture()
	f.storage.saveErr = errBoom
	_, err := f.svc.Upload(context.Background(), upload())
	if !errors.Is(err, errBoom) || len(f.storage.deleted) != 0 || len(f.repo.created) != 0 {
		t.Fatalf("got %v deleted %v", err, f.storage.deleted)
	}
}

// ---- lists ----

func TestListMine(t *testing.T) {
	f := newFixture()
	ctx := context.Background()
	docs, _ := f.svc.ListMine(ctx, domain.Principal{UserID: 3, Role: domain.RoleAluno})
	if docs[0].Recipient.UserID != 3 {
		t.Fatalf("aluno: %+v", docs)
	}
	_, _ = f.svc.ListMine(ctx, domain.Principal{UserID: 2, Role: domain.RoleProfessor})
	_, _ = f.svc.ListMine(ctx, domain.Principal{UserID: 1, Role: domain.RoleAdmin})
	_, _ = f.svc.List(ctx)
	_, _ = f.svc.ListPublic(ctx)
	if want := []string{"recipient", "all", "all", "all", "public"}; !slices.Equal(f.repo.listCalls, want) {
		t.Fatalf("calls %v, want %v", f.repo.listCalls, want)
	}
}

// ---- download ----

func seed(f *fixture) {
	f.storage.files["k1"] = []byte("hello")
	f.repo.docs[1] = domain.Document{ID: 1, FileName: "a.txt", BucketURL: "k1", IsPublic: true}
	f.repo.docs[2] = domain.Document{
		ID: 2, FileName: "b.txt", BucketURL: "https://s3/x/k1",
		Recipient: &domain.DocumentRecipient{UserID: 3, Username: "aluno"},
	}
}

func TestDownload(t *testing.T) {
	aluno := domain.Principal{UserID: 3, Role: domain.RoleAluno}
	otherAluno := domain.Principal{UserID: 4, Role: domain.RoleAluno}
	prof := domain.Principal{UserID: 2, Role: domain.RoleProfessor}
	tests := []struct {
		name string
		id   int
		p    domain.Principal
		want string // file name or error message
	}{
		{"professor any document", 1, prof, "a.txt"},
		{"aluno recipient", 2, aluno, "b.txt"},
		{"aluno not recipient", 2, otherAluno, "Access denied"},
		{"aluno no recipient", 1, aluno, "Access denied"},
		{"missing", 9, prof, "Document not found with id: 9"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture()
			seed(f)
			dl, err := f.svc.Download(context.Background(), tt.id, tt.p)
			if err != nil {
				if err.Error() != tt.want {
					t.Fatalf("got %v want %q", err, tt.want)
				}
				return
			}
			body, _ := io.ReadAll(dl.Content)
			if dl.FileName != tt.want || string(body) != "hello" || dl.Size != 5 {
				t.Fatalf("got %+v %q", dl, body)
			}
		})
	}
}

func TestDownloadPublic(t *testing.T) {
	f := newFixture()
	seed(f)
	ctx := context.Background()
	if dl, err := f.svc.DownloadPublic(ctx, 1); err != nil || dl.FileName != "a.txt" {
		t.Fatalf("public: %v", err)
	}
	_, err := f.svc.DownloadPublic(ctx, 2)
	var fb *domain.ForbiddenError
	if !errors.As(err, &fb) || fb.Message != "Document is not publicly accessible" {
		t.Fatalf("private: %v", err)
	}
	if _, err := f.svc.DownloadPublic(ctx, 9); err == nil || err.Error() != "Document not found with id: 9" {
		t.Fatalf("missing: %v", err)
	}
	f.storage.openErr = errBoom
	if _, err := f.svc.DownloadPublic(ctx, 1); !errors.Is(err, errBoom) {
		t.Fatalf("storage: %v", err)
	}
}

// ---- delete ----

func TestDelete(t *testing.T) {
	f := newFixture()
	seed(f)
	if err := f.svc.Delete(context.Background(), 2); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.storage.deleted, []string{"https://s3/x/k1"}) || !slices.Equal(f.repo.deleted, []int{2}) {
		t.Fatalf("deleted %v %v", f.storage.deleted, f.repo.deleted)
	}
	err := f.svc.Delete(context.Background(), 9)
	var nf *domain.NotFoundError
	if !errors.As(err, &nf) || err.Error() != "Document not found with id: 9" {
		t.Fatalf("missing: %v", err)
	}
}

func TestDeleteStorageFailureKeepsRow(t *testing.T) {
	f := newFixture()
	seed(f)
	f.storage.delErr = errBoom
	if err := f.svc.Delete(context.Background(), 1); !errors.Is(err, errBoom) || len(f.repo.deleted) != 0 {
		t.Fatalf("got %v %v", err, f.repo.deleted)
	}
}

func TestDeleteRowVanished(t *testing.T) {
	f := newFixture()
	seed(f)
	f.repo.deleteErr = domain.ErrNotFound
	if err := f.svc.Delete(context.Background(), 1); err == nil || err.Error() != "Document not found with id: 1" {
		t.Fatalf("got %v", err)
	}
}

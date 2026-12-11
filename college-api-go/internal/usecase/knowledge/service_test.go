package knowledge

import (
	"context"
	"errors"
	"strings"
	"testing"

	"mural-uni.local/college-api-go/internal/domain"
)

type fakeExtractor struct {
	text     string
	err      error
	detected string
	gotType  string
}

func (f *fakeExtractor) Detect([]byte, string) string { return f.detected }

func (f *fakeExtractor) Extract(_ []byte, ct string) (string, error) {
	f.gotType = ct
	return f.text, f.err
}

type fakeEmbedder struct {
	calls   int
	gotTask domain.EmbeddingTask
	err     error
	short   bool
}

func (f *fakeEmbedder) Embed(_ context.Context, texts []string, task domain.EmbeddingTask) ([][]float32, error) {
	f.calls++
	f.gotTask = task
	if f.err != nil {
		return nil, f.err
	}
	out := make([][]float32, len(texts))
	for i := range out {
		out[i] = []float32{float32(i)}
	}
	if f.short {
		out = out[:len(out)-1]
	}
	return out, nil
}

type savedDoc struct {
	model  string
	chunks []domain.EmbeddedChunk
}

type fakeStore struct {
	saved      map[int]savedDoc
	deleted    []int
	unindexed  []domain.KnowledgeDocument
	saveErr    error
	listModel  string
	deleteKeep string
}

func (f *fakeStore) SaveChunks(_ context.Context, id int, model string, chunks []domain.EmbeddedChunk) error {
	if f.saveErr != nil {
		return f.saveErr
	}
	if f.saved == nil {
		f.saved = map[int]savedDoc{}
	}
	f.saved[id] = savedDoc{model, chunks}
	return nil
}

func (f *fakeStore) ListUnindexed(_ context.Context, model string) ([]domain.KnowledgeDocument, error) {
	f.listModel = model
	return f.unindexed, nil
}

func (f *fakeStore) DeleteOtherModels(_ context.Context, id int, model string) error {
	f.deleted = append(f.deleted, id)
	f.deleteKeep = model
	return nil
}

type fakeTx struct{ calls int }

func (f *fakeTx) WithinTx(ctx context.Context, fn func(context.Context) error) error {
	f.calls++
	return fn(ctx)
}

type fakeFiles struct {
	missing map[string]bool
	read    []string
}

func (f *fakeFiles) ReadAll(_ context.Context, url string) ([]byte, error) {
	f.read = append(f.read, url)
	if f.missing[url] {
		return nil, errors.New("no such file")
	}
	return []byte("bytes of " + url), nil
}

func newTestService(ex *fakeExtractor, em *fakeEmbedder, st *fakeStore, enabled bool) (*Service, *fakeTx) {
	sp, _ := NewSplitter(DefaultChunkSize, DefaultChunkOverlap)
	tx := &fakeTx{}
	var e Embedder
	if em != nil {
		e = em
	}
	return NewService(Config{Model: "gemini-embedding-001", Enabled: enabled}, ex, sp, e, st, tx), tx
}

func TestIndexSplitsEmbedsAndStoresWithModel(t *testing.T) {
	ex := &fakeExtractor{text: strings.Repeat("word ", 500)} // 2500 chars → 3 chunks
	em, st := &fakeEmbedder{}, &fakeStore{}
	svc, _ := newTestService(ex, em, st, true)
	if !svc.Enabled() {
		t.Fatal("should be enabled")
	}
	if err := svc.Index(context.Background(), 7, "a.pdf", "application/pdf", []byte("x")); err != nil {
		t.Fatal(err)
	}
	got := st.saved[7]
	if got.model != "gemini-embedding-001" || len(got.chunks) != 3 {
		t.Fatalf("saved %+v", got)
	}
	for i, c := range got.chunks {
		if c.Index != i || c.Text == "" || len(c.Vector) != 1 {
			t.Fatalf("chunk %d: %+v", i, c)
		}
	}
	if em.calls != 1 || em.gotTask != domain.EmbeddingTaskDocument || ex.gotType != "application/pdf" {
		t.Fatalf("embedder %+v extractor %q", em, ex.gotType)
	}
}

func TestIndexBlankTextStoresNothing(t *testing.T) {
	em, st := &fakeEmbedder{}, &fakeStore{}
	svc, _ := newTestService(&fakeExtractor{text: " \n "}, em, st, true)
	if err := svc.Index(context.Background(), 1, "img.png", "image/png", nil); err != nil {
		t.Fatal(err)
	}
	if em.calls != 0 || len(st.saved) != 0 {
		t.Fatal("blank text must not be embedded")
	}
}

func TestIndexErrorsAbortTheUpload(t *testing.T) {
	boom := errors.New("boom")
	cases := map[string]struct {
		ex *fakeExtractor
		em *fakeEmbedder
		st *fakeStore
	}{
		"extraction": {&fakeExtractor{err: boom}, &fakeEmbedder{}, &fakeStore{}},
		"embedding":  {&fakeExtractor{text: "hello"}, &fakeEmbedder{err: boom}, &fakeStore{}},
		"count":      {&fakeExtractor{text: "hello"}, &fakeEmbedder{short: true}, &fakeStore{}},
		"store":      {&fakeExtractor{text: "hello"}, &fakeEmbedder{}, &fakeStore{saveErr: boom}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			svc, _ := newTestService(c.ex, c.em, c.st, true)
			if err := svc.Index(context.Background(), 1, "f", "text/plain", nil); err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestIndexDisabledIsANoOp(t *testing.T) {
	ex, st := &fakeExtractor{text: "hello"}, &fakeStore{}
	svc, _ := newTestService(ex, nil, st, false)
	if svc.Enabled() {
		t.Fatal("should be disabled")
	}
	if err := svc.Index(context.Background(), 1, "f", "text/plain", nil); err != nil {
		t.Fatal(err)
	}
	if len(st.saved) != 0 {
		t.Fatal("stored while disabled")
	}
	if _, err := svc.Reindex(context.Background(), &fakeFiles{}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("reindex while disabled: %v", err)
	}
}

func TestReindexReembedsMissingDocumentsAndDropsOtherModels(t *testing.T) {
	st := &fakeStore{unindexed: []domain.KnowledgeDocument{
		{ID: 1, FileName: "a.pdf", BucketURL: "u1"},
		{ID: 2, FileName: "b.pdf", BucketURL: "missing"},
		{ID: 3, FileName: "c.txt", BucketURL: "u3"},
	}}
	ex := &fakeExtractor{text: "some text", detected: "text/plain"}
	files := &fakeFiles{missing: map[string]bool{"missing": true}}
	svc, tx := newTestService(ex, &fakeEmbedder{}, st, true)

	rep, err := svc.Reindex(context.Background(), files)
	if err == nil || !strings.Contains(err.Error(), "document 2") {
		t.Fatalf("want an error naming document 2, got %v", err)
	}
	if rep != (ReindexReport{Documents: 3, Indexed: 2, Chunks: 2, Failed: 1}) {
		t.Fatalf("report %+v", rep)
	}
	if st.listModel != "gemini-embedding-001" || st.deleteKeep != "gemini-embedding-001" {
		t.Fatalf("model filters: %q %q", st.listModel, st.deleteKeep)
	}
	if len(st.deleted) != 2 || st.deleted[0] != 1 || st.deleted[1] != 3 {
		t.Fatalf("deleted other-model rows of %v", st.deleted)
	}
	if _, ok := st.saved[2]; ok {
		t.Fatal("failed document must be left untouched")
	}
	if tx.calls != 2 || ex.gotType != "text/plain" {
		t.Fatalf("tx calls %d, type %q", tx.calls, ex.gotType)
	}
}

func TestReindexKeepsOldRowsWhenEmbeddingFails(t *testing.T) {
	st := &fakeStore{unindexed: []domain.KnowledgeDocument{{ID: 1, BucketURL: "u"}}}
	svc, _ := newTestService(&fakeExtractor{text: "x"}, &fakeEmbedder{err: errors.New("429")}, st, true)
	rep, err := svc.Reindex(context.Background(), &fakeFiles{})
	if err == nil || rep.Failed != 1 || len(st.deleted) != 0 {
		t.Fatalf("rep %+v err %v deleted %v", rep, err, st.deleted)
	}
}

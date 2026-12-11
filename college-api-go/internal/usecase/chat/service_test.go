package chat

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"mural-uni.local/college-api-go/internal/domain"
)

type fakeEmbedder struct {
	err   error
	calls int
	task  domain.EmbeddingTask
	texts []string
}

func (f *fakeEmbedder) Embed(_ context.Context, texts []string, task domain.EmbeddingTask) ([][]float32, error) {
	f.calls++
	f.task, f.texts = task, texts
	if f.err != nil {
		return nil, f.err
	}
	return [][]float32{{0.6, 0.8}}, nil
}

type fakeSearcher struct {
	chunks []domain.KnowledgeChunk
	got    *SimilarityQuery
}

func (f *fakeSearcher) FindSimilar(_ context.Context, q SimilarityQuery) ([]domain.KnowledgeChunk, error) {
	f.got = &q
	return f.chunks, nil
}

func chunk(doc int, file, text string, idx int, public bool) domain.KnowledgeChunk {
	return domain.KnowledgeChunk{DocumentID: doc, FileName: file, Text: text, Index: idx, DocumentIsPublic: public}
}

func newSvc(em Embedder, s *fakeSearcher) *Service {
	return NewService(Config{Model: "m1", SimilarityThreshold: 0.7}, em, s)
}

func intp(i int) *int { return &i }

var user = &domain.Principal{UserID: 1, Username: "alice", Role: "professor"}

func TestAskReturnsChunkTextAndSource(t *testing.T) {
	em := &fakeEmbedder{}
	s := &fakeSearcher{chunks: []domain.KnowledgeChunk{chunk(1, "notes.pdf", "relevant content about AI", 0, true)}}
	ans, err := newSvc(em, s).Ask(context.Background(), user, "what is AI?", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ans.Answer != "relevant content about AI" {
		t.Fatalf("answer %q", ans.Answer)
	}
	want := []domain.ChatSource{{DocumentID: 1, FileName: "notes.pdf", ChunkIndex: 0, IsPublic: true}}
	if !reflect.DeepEqual(ans.Sources, want) {
		t.Fatalf("sources %+v", ans.Sources)
	}
	if em.task != domain.EmbeddingTaskQuery || em.texts[0] != "what is AI?" {
		t.Fatalf("embedder got %v %v", em.task, em.texts)
	}
	q := s.got
	if q.Limit != 5 || q.MaxDistance != 0.7 || q.Model != "m1" || q.PublicOnly || len(q.Vector) != 2 {
		t.Fatalf("query %+v", q)
	}
}

func TestAskJoinsChunksAndDedupesSources(t *testing.T) {
	s := &fakeSearcher{chunks: []domain.KnowledgeChunk{
		chunk(1, "doc.pdf", "first chunk", 0, true),
		chunk(2, "other.pdf", "middle", 3, false),
		chunk(1, "doc.pdf", "second chunk", 1, true),
	}}
	ans, err := newSvc(&fakeEmbedder{}, s).Ask(context.Background(), user, "q", intp(3))
	if err != nil {
		t.Fatal(err)
	}
	if ans.Answer != "first chunk\n\nmiddle\n\nsecond chunk" {
		t.Fatalf("answer %q", ans.Answer)
	}
	if len(ans.Sources) != 2 || ans.Sources[0].DocumentID != 1 || ans.Sources[0].ChunkIndex != 0 || ans.Sources[1].DocumentID != 2 {
		t.Fatalf("sources %+v", ans.Sources)
	}
	if s.got.Limit != 3 {
		t.Fatalf("limit %d", s.got.Limit)
	}
}

func TestAskFallback(t *testing.T) {
	ans, err := newSvc(&fakeEmbedder{}, &fakeSearcher{}).Ask(context.Background(), user, "unknown topic", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ans.Answer != "Eu não tenho essa informação na minha base de dados." || ans.Sources == nil || len(ans.Sources) != 0 {
		t.Fatalf("%+v", ans)
	}
}

func TestAskAnonymousSearchesPublicDocumentsOnly(t *testing.T) {
	s := &fakeSearcher{}
	if _, err := newSvc(&fakeEmbedder{}, s).Ask(context.Background(), nil, "q", nil); err != nil {
		t.Fatal(err)
	}
	if !s.got.PublicOnly {
		t.Fatal("anonymous callers must only see public documents")
	}
}

func TestAskErrors(t *testing.T) {
	boom := errors.New("provider down")
	em := &fakeEmbedder{err: boom}
	s := &fakeSearcher{}
	if _, err := newSvc(em, s).Ask(context.Background(), user, "q", nil); !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
	if s.got != nil {
		t.Fatal("must not search when embedding fails")
	}
	if _, err := newSvc(nil, s).Ask(context.Background(), user, "q", nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("disabled: %v", err)
	}
}

func TestAskValidation(t *testing.T) {
	long := make([]byte, 1001)
	for i := range long {
		long[i] = 'a'
	}
	cases := []struct {
		q      string
		chunks *int
		want   string
	}{
		{"", nil, "question: must not be blank"},
		{" \t", nil, "question: must not be blank"},
		{string(long), nil, "question: size must be between 0 and 1000"},
		{"q", intp(0), "contextChunks: must be greater than or equal to 1"},
		{"q", intp(11), "contextChunks: must be less than or equal to 10"},
	}
	for _, c := range cases {
		em := &fakeEmbedder{}
		_, err := newSvc(em, &fakeSearcher{}).Ask(context.Background(), user, c.q, c.chunks)
		var ve *domain.ValidationError
		if !errors.As(err, &ve) || err.Error() != c.want {
			t.Errorf("%q/%v: got %v, want %q", c.q, c.chunks, err, c.want)
		}
		if em.calls != 0 {
			t.Errorf("embedded an invalid question")
		}
	}
	// Validation comes first even when embeddings are disabled.
	var ve *domain.ValidationError
	if _, err := newSvc(nil, &fakeSearcher{}).Ask(context.Background(), nil, "", nil); !errors.As(err, &ve) {
		t.Fatalf("got %v", err)
	}
}

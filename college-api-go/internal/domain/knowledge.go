package domain

import (
	"strings"
	"unicode/utf16"
)

// Knowledge base (retrieval-only chat over embedded document chunks).

// ChatFallbackAnswer is returned when no chunk is similar enough (legacy
// ChatService text, kept verbatim).
const ChatFallbackAnswer = "Eu não tenho essa informação na minha base de dados."

// Chat request limits (legacy ChatRequest bean validation).
const (
	ChatDefaultContextChunks = 5
	ChatMinContextChunks     = 1
	ChatMaxContextChunks     = 10
	ChatQuestionMaxLength    = 1000 // UTF-16 code units, like Java String.length()
)

// EmbeddingTask tells the embedding model how the vector will be used, so
// documents and queries land in compatible regions of the vector space.
type EmbeddingTask int

// Embedding tasks.
const (
	EmbeddingTaskDocument EmbeddingTask = iota + 1 // a chunk stored for retrieval
	EmbeddingTaskQuery                             // a chat question
)

// KnowledgeChunk is one stored chunk of a knowledge-base document together
// with the document fields chat reports as its source.
type KnowledgeChunk struct {
	DocumentID       int
	FileName         string
	DocumentIsPublic bool
	Index            int
	Text             string
}

// EmbeddedChunk is a chunk ready to be stored.
type EmbeddedChunk struct {
	Index  int
	Text   string
	Vector []float32
}

// KnowledgeDocument identifies a knowledge-base document whose stored file
// must be (re-)indexed.
type KnowledgeDocument struct {
	ID        int
	FileName  string
	BucketURL string
}

// ChatQuestion is a validated chat request.
type ChatQuestion struct {
	Text          string
	ContextChunks int
}

// NewChatQuestion applies the legacy ChatRequest rules: question @NotBlank
// and @Size(max=1000); contextChunks @Min(1) @Max(10), default 5. Messages
// are Hibernate Validator's defaults, as Spring reported them.
func NewChatQuestion(question string, contextChunks *int) (ChatQuestion, error) {
	if IsJavaBlank(question) {
		return ChatQuestion{}, &ValidationError{Field: "question", Message: "must not be blank"}
	}
	if JavaLength(question) > ChatQuestionMaxLength {
		return ChatQuestion{}, &ValidationError{Field: "question", Message: "size must be between 0 and 1000"}
	}
	n := ChatDefaultContextChunks
	if contextChunks != nil {
		n = *contextChunks
		if n < ChatMinContextChunks {
			return ChatQuestion{}, &ValidationError{Field: "contextChunks", Message: "must be greater than or equal to 1"}
		}
		if n > ChatMaxContextChunks {
			return ChatQuestion{}, &ValidationError{Field: "contextChunks", Message: "must be less than or equal to 10"}
		}
	}
	return ChatQuestion{Text: question, ContextChunks: n}, nil
}

// ChatSource is a document that contributed to an answer.
type ChatSource struct {
	DocumentID int
	FileName   string
	ChunkIndex int
	IsPublic   bool
}

// ChatAnswer is the retrieval result.
type ChatAnswer struct {
	Answer  string
	Sources []ChatSource
}

// NewChatAnswer builds the answer from the retrieved chunks (most similar
// first): their texts joined by a blank line, or the fallback text when there
// are none; sources deduplicated by document, keeping the first chunk seen.
func NewChatAnswer(chunks []KnowledgeChunk) ChatAnswer {
	if len(chunks) == 0 {
		return ChatAnswer{Answer: ChatFallbackAnswer, Sources: []ChatSource{}}
	}
	texts := make([]string, len(chunks))
	sources := make([]ChatSource, 0, len(chunks))
	seen := make(map[int]bool, len(chunks))
	for i, c := range chunks {
		texts[i] = c.Text
		if seen[c.DocumentID] {
			continue
		}
		seen[c.DocumentID] = true
		sources = append(sources, ChatSource{
			DocumentID: c.DocumentID,
			FileName:   c.FileName,
			ChunkIndex: c.Index,
			IsPublic:   c.DocumentIsPublic,
		})
	}
	return ChatAnswer{Answer: strings.Join(texts, "\n\n"), Sources: sources}
}

// IsJavaWhitespace reports Java's Character.isWhitespace: Unicode space
// separators except the non-breaking ones, plus \t \n \v \f \r and the
// information separators U+001C..U+001F.
func IsJavaWhitespace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', 0x1C, 0x1D, 0x1E, 0x1F, ' ',
		0x1680, 0x2028, 0x2029, 0x205F, 0x3000:
		return true
	case 0x00A0, 0x2007, 0x202F:
		return false
	}
	return r >= 0x2000 && r <= 0x200A
}

// IsJavaBlank is Java's String.isBlank.
func IsJavaBlank(s string) bool {
	for _, r := range s {
		if !IsJavaWhitespace(r) {
			return false
		}
	}
	return true
}

// JavaLength is Java's String.length(): the number of UTF-16 code units.
func JavaLength(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

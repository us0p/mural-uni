package domain

import (
	"strings"
	"testing"
)

func TestJavaStringHelpers(t *testing.T) {
	if JavaLength("a😀é") != 4 {
		t.Fatal("😀 is two UTF-16 code units")
	}
	for _, r := range []rune{' ', '\t', '\n', '\v', '\f', '\r', 0x1C, 0x1F, 0x2003, 0x3000} {
		if !IsJavaWhitespace(r) {
			t.Errorf("%U should be whitespace", r)
		}
	}
	for _, r := range []rune{'a', 0xA0, 0x2007, 0x202F, 0x85} {
		if IsJavaWhitespace(r) {
			t.Errorf("%U should not be whitespace", r)
		}
	}
	if !IsJavaBlank("") || !IsJavaBlank("  \n") || IsJavaBlank(" ") {
		t.Fatal("IsJavaBlank")
	}
}

func TestNewChatQuestionDefaultsAndLimits(t *testing.T) {
	q, err := NewChatQuestion("hi", nil)
	if err != nil || q.ContextChunks != 5 {
		t.Fatalf("%+v %v", q, err)
	}
	ten := 10
	if q, err := NewChatQuestion(strings.Repeat("a", 1000), &ten); err != nil || q.ContextChunks != 10 {
		t.Fatalf("%+v %v", q, err)
	}
	// 500 emoji = 1000 UTF-16 units: allowed; one more is not.
	if _, err := NewChatQuestion(strings.Repeat("😀", 500), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := NewChatQuestion(strings.Repeat("😀", 500)+"a", nil); err == nil {
		t.Fatal("1001 units accepted")
	}
}

func TestNewChatAnswer(t *testing.T) {
	a := NewChatAnswer(nil)
	if a.Answer != ChatFallbackAnswer || a.Sources == nil || len(a.Sources) != 0 {
		t.Fatalf("%+v", a)
	}
	a = NewChatAnswer([]KnowledgeChunk{
		{DocumentID: 2, FileName: "b", Index: 4, Text: "x"},
		{DocumentID: 2, FileName: "b", Index: 1, Text: "y"},
	})
	if a.Answer != "x\n\ny" || len(a.Sources) != 1 || a.Sources[0].ChunkIndex != 4 {
		t.Fatalf("%+v", a)
	}
}

package knowledge

import (
	"errors"
	"strings"
	"unicode/utf16"

	"mural-uni.local/college-api-go/internal/domain"
)

// Legacy defaults (text.splitter.chunk-size / chunk-overlap).
const (
	DefaultChunkSize    = 1000
	DefaultChunkOverlap = 200
)

// Splitter is a port of the legacy FixedSizeTextSplitter. Sizes are counted
// in UTF-16 code units, like Java String indexes, and break points are chosen
// the same way (paragraph > newline > sentence past the window's midpoint,
// else the last space inside the window, else a hard cut).
//
// Two deliberate differences, both only where Java misbehaved:
//   - Forward progress is guaranteed. Java computed the next start as
//     end-overlap even when a break point landed within `overlap` units of
//     the window start, which looped forever (or threw on a negative index).
//     Here, when end-overlap would not move past start, the next window starts
//     at end (no overlap for that step).
//   - A hard cut never separates a surrogate pair, so every chunk is valid
//     UTF-8 (Java produced lone surrogates, which Postgres TEXT rejects).
type Splitter struct {
	size, overlap int
}

// NewSplitter validates the sizes like the Java constructor.
func NewSplitter(chunkSize, chunkOverlap int) (*Splitter, error) {
	if chunkSize <= 0 || chunkOverlap < 0 {
		return nil, errors.New("chunkSize must be positive and chunkOverlap non-negative")
	}
	if chunkOverlap >= chunkSize {
		return nil, errors.New("chunkOverlap must be less than chunkSize")
	}
	return &Splitter{size: chunkSize, overlap: chunkOverlap}, nil
}

// Split returns the non-blank chunks of text, each stripped of surrounding
// whitespace and at most chunkSize UTF-16 code units long.
func (s *Splitter) Split(text string) []string {
	units, spans := s.spans(text)
	chunks := make([]string, 0, len(spans))
	for _, sp := range spans {
		chunk := javaStrip(string(utf16.Decode(units[sp[0]:sp[1]])))
		if chunk != "" {
			chunks = append(chunks, chunk)
		}
	}
	return chunks
}

// spans returns the stripped text as UTF-16 and the [start,end) windows the
// chunks are cut from (before each chunk is stripped).
func (s *Splitter) spans(text string) ([]uint16, [][2]int) {
	if domain.IsJavaBlank(text) {
		return nil, nil
	}
	u := utf16.Encode([]rune(javaStrip(text)))
	n := len(u)
	var out [][2]int
	start := 0
	for start < n {
		end := min(start+s.size, n)
		if end < n {
			if b := s.breakPoint(u, start, end); b > start {
				end = b
			}
			if splitsPair(u, end) {
				if end-1 > start {
					end-- // keep the pair together
				} else {
					end++ // chunkSize 1: the pair cannot shrink
				}
			}
		}
		out = append(out, [2]int{start, end})
		if end == n {
			break
		}
		next := end - s.overlap
		if next <= start {
			next = end // Java looped forever here
		}
		if splitsPair(u, next) {
			if next-1 > start {
				next--
			} else {
				next++
			}
		}
		start = next
	}
	return u, out
}

// breakPoint is the legacy findBreakPoint. lastIndexOf(x, end) in Java finds
// the last occurrence starting at or before end.
func (s *Splitter) breakPoint(u []uint16, start, end int) int {
	mid := start + s.size/2
	if p := lastIndexPair(u, '\n', '\n', end); p > mid {
		return p + 2
	}
	if p := lastIndex(u, '\n', end); p > mid {
		return p + 1
	}
	if p := lastIndexPair(u, '.', ' ', end); p > mid {
		return p + 2
	}
	if p := lastIndex(u, ' ', end); p > start {
		return p + 1
	}
	return end
}

func lastIndex(u []uint16, c uint16, from int) int {
	for i := min(from, len(u)-1); i >= 0; i-- {
		if u[i] == c {
			return i
		}
	}
	return -1
}

func lastIndexPair(u []uint16, a, b uint16, from int) int {
	for i := min(from, len(u)-2); i >= 0; i-- {
		if u[i] == a && u[i+1] == b {
			return i
		}
	}
	return -1
}

// splitsPair reports whether cutting before index i separates a surrogate pair.
func splitsPair(u []uint16, i int) bool {
	return i > 0 && i < len(u) && u[i-1] >= 0xD800 && u[i-1] < 0xDC00 && u[i] >= 0xDC00 && u[i] < 0xE000
}

// javaStrip is Java's String.strip().
func javaStrip(s string) string {
	return strings.TrimFunc(s, domain.IsJavaWhitespace)
}

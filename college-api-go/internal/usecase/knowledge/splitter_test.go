package knowledge

import (
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"

	"mural-uni.local/college-api-go/internal/domain"
)

func mustSplitter(t testing.TB, size, overlap int) *Splitter {
	t.Helper()
	s, err := NewSplitter(size, overlap)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestNewSplitterValidation(t *testing.T) {
	for _, c := range []struct{ size, overlap int }{{10, 10}, {10, 11}, {0, 0}, {10, -1}} {
		if _, err := NewSplitter(c.size, c.overlap); err == nil {
			t.Errorf("NewSplitter(%d,%d) accepted", c.size, c.overlap)
		}
	}
}

func TestSplitBasics(t *testing.T) {
	s := mustSplitter(t, DefaultChunkSize, DefaultChunkOverlap)
	if got := s.Split(""); len(got) != 0 {
		t.Fatalf("empty: %q", got)
	}
	if got := s.Split(" \n\t  "); len(got) != 0 {
		t.Fatalf("blank: %q", got)
	}
	if got := s.Split("  hello world \n"); len(got) != 1 || got[0] != "hello world" {
		t.Fatalf("short: %q", got)
	}
	// U+00A0 is not whitespace for Java's strip().
	if got := s.Split(" x "); len(got) != 1 || got[0] != " x " {
		t.Fatalf("nbsp: %q", got)
	}
}

func TestSplitPrefersParagraphBreaks(t *testing.T) {
	s := mustSplitter(t, 100, 20)
	p1 := strings.Repeat("a", 70)
	p2 := strings.Repeat("b", 70)
	got := s.Split(p1 + "\n\n" + p2)
	// Window [0,100): paragraph break at 70 > midpoint 50 → cut at 72.
	if len(got) != 2 || got[0] != p1 {
		t.Fatalf("got %q", got)
	}
	// Next start = 72-20 = 52, so the overlap repeats the tail of p1.
	if want := strings.Repeat("a", 18) + "\n\n" + p2; got[1] != want {
		t.Fatalf("second chunk %q", got[1])
	}
}

func TestSplitSentenceAndWordBreaks(t *testing.T) {
	s := mustSplitter(t, 40, 10)
	text := "First sentence is here. Second sentence follows here and continues on."
	got := s.Split(text)
	if got[0] != "First sentence is here." {
		t.Fatalf("sentence break: %q", got)
	}
	for _, c := range got {
		if domain.JavaLength(c) > 40 {
			t.Fatalf("chunk too long: %q", c)
		}
	}
}

func TestSplitHardCutWithoutSpaces(t *testing.T) {
	s := mustSplitter(t, DefaultChunkSize, DefaultChunkOverlap)
	text := strings.Repeat("x", 2500)
	got := s.Split(text)
	// Windows [0,1000) [800,1800) [1600,2500).
	if len(got) != 3 || len(got[0]) != 1000 || len(got[1]) != 1000 || len(got[2]) != 900 {
		t.Fatalf("lens: %d", len(got))
	}
}

// The legacy infinite loop: the only space in the window sits within
// `overlap` units of its start, so end-overlap never passed start.
func TestSplitTerminatesOnLegacyLoopInput(t *testing.T) {
	s := mustSplitter(t, DefaultChunkSize, DefaultChunkOverlap)
	text := "ab " + strings.Repeat("y", 3000)
	got := s.Split(text)
	if len(got) == 0 || got[0] != "ab" {
		t.Fatalf("got %d chunks, first %q", len(got), got[0])
	}
	checkSplit(t, s, text)
	// Starting later in the text: 900 y, a space, then no spaces.
	text = strings.Repeat("y", 900) + " " + strings.Repeat("z", 5000)
	if got := s.Split(text); len(got) < 6 {
		t.Fatalf("got %d chunks", len(got))
	}
}

func TestSplitCountsUTF16Units(t *testing.T) {
	s := mustSplitter(t, 10, 2)
	text := strings.Repeat("😀", 12) // 24 UTF-16 units
	for _, c := range s.Split(text) {
		if !utf8.ValidString(c) || strings.ContainsRune(c, utf8.RuneError) {
			t.Fatalf("broken surrogate pair in %q", c)
		}
		if n := domain.JavaLength(c); n > 10 {
			t.Fatalf("chunk of %d units", n)
		}
	}
}

// checkSplit verifies the splitter's invariants on one input.
func checkSplit(t *testing.T, s *Splitter, text string) {
	t.Helper()
	units, spans := s.spans(text)
	n := len(units)
	covered := make([]bool, n)
	prev := -1
	for _, sp := range spans {
		if sp[0] <= prev {
			t.Fatalf("no forward progress: start %d after %d", sp[0], prev)
		}
		prev = sp[0]
		if sp[0] < 0 || sp[1] > n || sp[0] >= sp[1] {
			t.Fatalf("bad span %v of %d", sp, n)
		}
		// Java could overshoot by the 2-unit paragraph break, plus one unit
		// to keep a surrogate pair together.
		if sp[1]-sp[0] > s.size+3 {
			t.Fatalf("span %v longer than %d", sp, s.size)
		}
		for i := sp[0]; i < sp[1]; i++ {
			covered[i] = true
		}
	}
	for i, c := range covered {
		if !c {
			t.Fatalf("unit %d (%q) not covered", i, string(utf16.Decode(units[i:i+1])))
		}
	}
	if len(spans) > 0 && spans[len(spans)-1][1] != n {
		t.Fatal("last span does not reach the end")
	}
	for _, c := range s.Split(text) {
		if domain.IsJavaBlank(c) || c != javaStrip(c) {
			t.Fatalf("chunk not stripped / blank: %q", c)
		}
		if !utf8.ValidString(c) {
			t.Fatalf("invalid UTF-8 chunk %q", c)
		}
	}
}

func TestSplitProperties(t *testing.T) {
	inputs := []string{
		"a", " a ", "ab " + strings.Repeat("y", 3000),
		strings.Repeat("word ", 1000), strings.Repeat("line\n", 900),
		strings.Repeat("Sentence. ", 700), strings.Repeat("para\n\n", 600),
		strings.Repeat("é😀 ", 900), strings.Repeat(" ", 3) + strings.Repeat("x y", 2000),
	}
	sizes := [][2]int{{1000, 200}, {10, 9}, {2, 1}, {1, 0}, {50, 0}, {7, 3}}
	for _, in := range inputs {
		for _, sz := range sizes {
			checkSplit(t, mustSplitter(t, sz[0], sz[1]), in)
		}
	}
}

func FuzzSplit(f *testing.F) {
	f.Add("ab "+strings.Repeat("y", 300), 100, 20)
	f.Add(strings.Repeat("x", 50), 10, 9)
	f.Add("a\n\nb. c d", 3, 1)
	f.Add("😀😀😀 😀", 2, 1)
	f.Fuzz(func(t *testing.T, text string, size, overlap int) {
		if len(text) > 5000 {
			text = text[:5000]
		}
		size = 1 + abs(size)%300
		overlap = abs(overlap) % size
		checkSplit(t, mustSplitter(t, size, overlap), text)
	})
}

func abs(x int) int {
	if x < 0 {
		if x == -x { // math.MinInt
			return 0
		}
		return -x
	}
	return x
}

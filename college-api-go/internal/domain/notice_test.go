package domain_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"mural-uni.local/college-api-go/internal/domain"
)

func intPtr(i int) *int { return &i }

func TestNoticeDraftValidate(t *testing.T) {
	ok := domain.NoticeDraft{Title: "t", MarkdownContent: "c", CategoryID: intPtr(1)}
	tests := []struct {
		name  string
		draft func(d domain.NoticeDraft) domain.NoticeDraft
		want  string
	}{
		{"valid", func(d domain.NoticeDraft) domain.NoticeDraft { return d }, ""},
		{"blank title", func(d domain.NoticeDraft) domain.NoticeDraft { d.Title = "  "; return d }, "title: must not be blank"},
		{"long title", func(d domain.NoticeDraft) domain.NoticeDraft {
			d.Title = strings.Repeat("a", 201)
			return d
		}, "title: size must be between 0 and 200"},
		{"title at limit counts UTF-16 units", func(d domain.NoticeDraft) domain.NoticeDraft {
			d.Title = strings.Repeat("é", 200)
			return d
		}, ""},
		{"emoji counts twice", func(d domain.NoticeDraft) domain.NoticeDraft {
			d.Title = strings.Repeat("😀", 101)
			return d
		}, "title: size must be between 0 and 200"},
		{"long content", func(d domain.NoticeDraft) domain.NoticeDraft {
			d.MarkdownContent = strings.Repeat("a", 50_001)
			return d
		}, "markdownContent: size must be between 0 and 50000"},
		{"missing category", func(d domain.NoticeDraft) domain.NoticeDraft { d.CategoryID = nil; return d }, "categoryId: must not be null"},
		{
			"all at once", func(domain.NoticeDraft) domain.NoticeDraft { return domain.NoticeDraft{} },
			"title: must not be blank, markdownContent: must not be blank, categoryId: must not be null",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.draft(ok).Validate()
			if tc.want == "" {
				if err != nil {
					t.Fatalf("unexpected %v", err)
				}
				return
			}
			var v *domain.ValidationError
			if !errors.As(err, &v) || err.Error() != tc.want {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestNewNoticePage(t *testing.T) {
	tests := []struct {
		total      int64
		size, want int
	}{{0, 10, 0}, {1, 10, 1}, {10, 10, 1}, {11, 10, 2}, {25, 5, 5}}
	for _, tc := range tests {
		p := domain.NewNoticePage(nil, 0, tc.size, tc.total)
		if p.TotalPages != tc.want || p.Content == nil {
			t.Fatalf("total=%d size=%d: pages %d", tc.total, tc.size, p.TotalPages)
		}
	}
}

func TestDaysOnPlatform(t *testing.T) {
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { v := now.Add(-d); return &v }
	tests := []struct {
		first *time.Time
		want  int64
	}{
		{nil, 0},
		{at(0), 0},
		{at(23*time.Hour + 59*time.Minute), 0},
		{at(24 * time.Hour), 1},
		{at(10*24*time.Hour + time.Hour), 10},
		{at(-36 * time.Hour), -1}, // future first login truncates toward zero, as ChronoUnit does
	}
	for _, tc := range tests {
		if got := domain.DaysOnPlatform(tc.first, now); got != tc.want {
			t.Fatalf("first=%v: got %d want %d", tc.first, got, tc.want)
		}
	}
}

func TestEventAndAuthorRules(t *testing.T) {
	for name, want := range map[string]bool{"evento": true, "EVENTO": true, "Evento": true, "eventos": false, "geral": false} {
		if domain.IsEventCategory(name) != want {
			t.Fatalf("IsEventCategory(%q) != %v", name, want)
		}
	}
	if !(domain.Notice{Category: domain.NoticeCategory{Name: "Evento"}}).IsEvent() {
		t.Fatal("Notice.IsEvent")
	}
	for role, want := range map[string]bool{"admin": true, "professor": true, "aluno": false, "": false, "Admin": false} {
		if domain.CanAuthorNotices(role) != want {
			t.Fatalf("CanAuthorNotices(%q) != %v", role, want)
		}
	}
	if !errors.Is(domain.ErrPresenceNotEvent, domain.ErrForbidden) {
		t.Fatal("ErrPresenceNotEvent must be forbidden")
	}
}

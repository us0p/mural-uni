package domain

import (
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// Category names the business logic refers to by name (case-insensitively).
// Renaming these categories changes stats and event presence behavior.
const (
	CategoryEvento  = "evento"
	CategoryEstagio = "estágio"
	CategoryGeral   = "geral"
)

// CategoryNameMaxLength is the notice_category.name column size.
const CategoryNameMaxLength = 20

// NoticeCategory classifies notices.
type NoticeCategory struct {
	ID   int
	Name string
}

// ValidateCategoryName applies the legacy @NotBlank @Size(max=20) rules.
// Length is counted in UTF-16 units, as Java's String.length() does.
func ValidateCategoryName(name string) error {
	if strings.TrimSpace(name) == "" {
		return &ValidationError{Field: "name", Message: "must not be blank"}
	}
	if len(utf16.Encode([]rune(name))) > CategoryNameMaxLength {
		return &ValidationError{Field: "name", Message: "size must be between 0 and 20"}
	}
	return nil
}

// Stats are the public landing-page figures.
type Stats struct {
	SemesterEventCount int64
	JobPostCount       int64
	ConnectedStudents  int64
	LatestNews         *string // nil when there are no active notices
}

// Notice field limits (legacy NoticeRequest: @Size(max=200), @Size(max=50_000)).
const (
	NoticeTitleMaxLength   = 200
	NoticeContentMaxLength = 50_000
)

// Notice is a user-authored markdown post. DeletedAt is set by a soft delete.
type Notice struct {
	CreatedAt       time.Time
	UpdatedAt       time.Time
	DeletedAt       *time.Time
	CoverImgURL     *string
	Username        string
	Title           string
	MarkdownContent string
	Category        NoticeCategory
	ID              int
	UserID          int
}

// IsEvent reports whether the notice belongs to the "evento" category, the
// only one students can mark presence for.
func (n Notice) IsEvent() bool { return IsEventCategory(n.Category.Name) }

// IsEventCategory compares a category name with "evento" case-insensitively
// (Java equalsIgnoreCase).
func IsEventCategory(name string) bool { return strings.EqualFold(name, CategoryEvento) }

// NoticeDraft is the author-supplied content of a notice (create and update).
// CategoryID is a pointer because the legacy API reported a missing id as a
// validation error ("must not be null").
type NoticeDraft struct {
	CategoryID      *int
	CoverImgURL     *string
	Title           string
	MarkdownContent string
}

// Validate applies the legacy bean-validation rules. Every violation is
// reported, joined as "field: message, field: message" the way the Spring
// handler rendered MethodArgumentNotValidException. Lengths are counted in
// UTF-16 units, as Java's String.length() does.
func (d NoticeDraft) Validate() error {
	var violations []ValidationError
	check := func(field, value string, maxLen int) {
		switch {
		case strings.TrimSpace(value) == "":
			violations = append(violations, ValidationError{Field: field, Message: "must not be blank"})
		case len(utf16.Encode([]rune(value))) > maxLen:
			violations = append(violations, ValidationError{
				Field: field, Message: "size must be between 0 and " + strconv.Itoa(maxLen),
			})
		}
	}
	check("title", d.Title, NoticeTitleMaxLength)
	check("markdownContent", d.MarkdownContent, NoticeContentMaxLength)
	if d.CategoryID == nil {
		violations = append(violations, ValidationError{Field: "categoryId", Message: "must not be null"})
	}
	return joinViolations(violations)
}

// joinViolations folds several violations into one ValidationError whose
// Error() reads "f1: m1, f2: m2" (Field holds the first field name).
func joinViolations(vs []ValidationError) error {
	if len(vs) == 0 {
		return nil
	}
	parts := make([]string, 0, len(vs)-1)
	for _, v := range vs[1:] {
		parts = append(parts, v.Error())
	}
	msg := vs[0].Message
	if len(parts) > 0 {
		msg += ", " + strings.Join(parts, ", ")
	}
	return &ValidationError{Field: vs[0].Field, Message: msg}
}

// NoticePage is one page of notices (Spring Page semantics).
type NoticePage struct {
	Content       []Notice
	TotalElements int64
	Page          int
	Size          int
	TotalPages    int
}

// NewNoticePage computes TotalPages as Spring's PageImpl does: ceil(total/size).
func NewNoticePage(content []Notice, page, size int, total int64) NoticePage {
	if content == nil {
		content = []Notice{}
	}
	totalPages := 1
	if size > 0 {
		totalPages = int((total + int64(size) - 1) / int64(size))
	}
	return NoticePage{Content: content, Page: page, Size: size, TotalElements: total, TotalPages: totalPages}
}

// CanAuthorNotices is the legacy @PreAuthorize("hasAnyAuthority('admin',
// 'professor')") on notice writes.
func CanAuthorNotices(role string) bool { return role == RoleAdmin || role == RoleProfessor }

// Subscriber is a user subscribed to a notice category's email notifications.
type Subscriber struct {
	Email    string
	Username string
}

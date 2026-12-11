package domain

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
)

// Column sizes of the users table (legacy UserRequest @Size limits).
const (
	UsernameMaxLength = 20
	EmailMaxLength    = 254
	PhoneMaxLength    = 20
	RAMaxLength       = 10

	// PasswordMinLength and PasswordMaxLength are the legacy @Size(min=8, max=72)
	// bounds, counted in UTF-16 units as Java's String.length() does.
	PasswordMinLength = 8
	PasswordMaxLength = 72
)

// Messages kept verbatim from the Java exceptions.
const (
	InvalidCredentialsMessage = "Invalid username or password"
	InvalidResetTokenMessage  = "Token inválido, expirado ou já utilizado" //nolint:gosec // G101: user-facing message, not a credential
	SelfDeleteMessage         = "Você não pode excluir sua própria conta."
)

var (
	// ErrInvalidCredentials is a failed login (HTTP 401 with InvalidCredentialsMessage).
	ErrInvalidCredentials = errors.New("invalid credentials")
	// ErrInvalidResetToken is an unknown, expired or used password token
	// (HTTP 400 with InvalidResetTokenMessage).
	ErrInvalidResetToken = errors.New("invalid, expired or used password token")
)

// User is a row of the users table with its role.
type User struct {
	ID           int
	Username     string
	Email        string
	PhoneNumber  *string
	RA           *string
	Role         Role
	PasswordHash *string // nil until the user sets a password
	TokenVersion int
	FirstLoginAt *time.Time
}

// Principal returns the identity a token for u asserts.
func (u User) Principal() Principal {
	return Principal{Username: u.Username, UserID: u.ID, Role: u.Role.Name}
}

// UserInput is the create/update payload (legacy UserRequest).
type UserInput struct {
	Username    string
	Email       string
	PhoneNumber *string
	RA          *string
	RoleID      *int
}

// Validate applies the legacy bean-validation rules and reports every
// violation, joined like Spring's "field: message, field: message".
func (in UserInput) Validate() error {
	var v violations
	v.notBlank("username", in.Username)
	v.maxLen("username", in.Username, UsernameMaxLength)
	if in.RoleID == nil {
		v.add("roleId", "must not be null")
	}
	if in.RA != nil {
		v.maxLen("ra", *in.RA, RAMaxLength)
	}
	v.notBlank("email", in.Email)
	v.email("email", in.Email)
	v.maxLen("email", in.Email, EmailMaxLength)
	if in.PhoneNumber != nil {
		v.maxLen("phoneNumber", *in.PhoneNumber, PhoneMaxLength)
	}
	return v.err()
}

// ValidateLogin applies the legacy LoginRequest rules.
func ValidateLogin(username, password string) error {
	var v violations
	v.notBlank("username", username)
	v.notBlank("password", password)
	return v.err()
}

// ValidateSetPassword applies the legacy SetPasswordRequest rules.
func ValidateSetPassword(token, password string) error {
	var v violations
	v.notBlank("token", token)
	v.notBlank("password", password)
	if n := utf16Len(password); n < PasswordMinLength || n > PasswordMaxLength {
		v.add("password", "size must be between 8 and 72")
	}
	return v.err()
}

// ValidateForgotPassword applies the legacy ForgotPasswordRequest rules.
func ValidateForgotPassword(email string) error {
	var v violations
	v.notBlank("email", email)
	v.email("email", email)
	return v.err()
}

// UserPage is one page of users (Spring Data Page semantics).
type UserPage struct {
	Content       []User
	Page          int
	Size          int
	TotalElements int64
	TotalPages    int
}

// NewUserPage builds a page; totalPages is ceil(total/size) as in Spring.
func NewUserPage(content []User, page, size int, total int64) UserPage {
	if content == nil {
		content = []User{}
	}
	pages := 1
	if size > 0 {
		pages = int((total + int64(size) - 1) / int64(size))
	}
	return UserPage{Content: content, Page: page, Size: size, TotalElements: total, TotalPages: pages}
}

// UserQuery selects a page of users. Search is matched with ILIKE '%s%'
// (wildcards in Search are not escaped, as in Java); blank means no filter.
type UserQuery struct {
	Search string
	Page   int
	Size   int
}

// HasSearch reports whether Search filters anything (Java's isBlank).
func (q UserQuery) HasSearch() bool {
	return strings.TrimFunc(q.Search, isJavaWhitespace) != ""
}

// isJavaWhitespace is Character.isWhitespace: Unicode separators except the
// no-break spaces, plus the ASCII control separators.
func isJavaWhitespace(r rune) bool {
	switch r {
	case '\u00a0', '\u2007', '\u202f':
		return false
	case '\t', '\n', '\v', '\f', '\r', 0x1c, 0x1d, 0x1e, 0x1f:
		return true
	}
	return unicode.Is(unicode.Z, r)
}

// Offset is the first row of the page.
func (q UserQuery) Offset() int64 { return int64(q.Page) * int64(q.Size) }

// PasswordResetToken is a one-time token stored as its SHA-256 hex hash.
type PasswordResetToken struct {
	ID        int
	UserID    int
	TokenHash string
	ExpiresAt time.Time
	UsedAt    *time.Time
}

// Usable reports whether the token was never used and has not expired.
func (t PasswordResetToken) Usable(now time.Time) bool {
	return t.UsedAt == nil && !t.ExpiresAt.Before(now)
}

// HashResetToken is the legacy TokenHashUtil.sha256Hex.
func HashResetToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// NewRawResetToken returns 32 random bytes, hex encoded (64 characters).
func NewRawResetToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// ---- validation helpers (Hibernate Validator messages) ----

type violations []string

func (v *violations) add(field, msg string) { *v = append(*v, field+": "+msg) }

func (v *violations) notBlank(field, s string) {
	// Hibernate's NotBlankValidator uses String.trim(), which strips every
	// character <= U+0020 and nothing else.
	if strings.TrimFunc(s, func(r rune) bool { return r <= ' ' }) == "" {
		v.add(field, "must not be blank")
	}
}

func (v *violations) maxLen(field, s string, maxLen int) {
	if utf16Len(s) > maxLen {
		v.add(field, "size must be between 0 and "+strconv.Itoa(maxLen))
	}
}

func (v *violations) email(field, s string) {
	if !IsWellFormedEmail(s) {
		v.add(field, "must be a well-formed email address")
	}
}

func (v violations) err() error {
	if len(v) == 0 {
		return nil
	}
	field, msg, _ := strings.Cut(strings.Join(v, ", "), ": ")
	return &ValidationError{Field: field, Message: msg}
}

func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

// Regular expressions of Hibernate Validator's AbstractEmailValidator and
// DomainNameUtil (case-insensitive).
var (
	localAtom       = "[a-z0-9!#$%&'*+/=?^_`{|}~\\x{80}-\\x{FFFF}-]"
	localQuotedAtom = "(?:[a-z0-9!#$%&'*.(),<>\\[\\]:;  @+/=?^_`{|}~\\x{80}-\\x{FFFF}-]|\\\\\\\\|\\\\\")"
	localWord       = "(?:" + localAtom + "+|\"" + localQuotedAtom + "+\")"
	localPartRe     = regexp.MustCompile("(?i)^" + localWord + "(?:\\." + localWord + ")*$")

	domainChar   = "[a-z\\x{80}-\\x{FFFF}0-9!#$%&'*+/=?^_`{|}~]"
	domainLabel  = "(?:" + domainChar + "-*)*" + domainChar + "+"
	emailDomainR = regexp.MustCompile("(?i)^(?:" + domainLabel + "(?:\\." + domainLabel + ")*" +
		"|\\[[0-9]{1,3}\\.[0-9]{1,3}\\.[0-9]{1,3}\\.[0-9]{1,3}\\]" +
		"|\\[IPv6:[0-9a-f:.]+\\])$")
)

// IsWellFormedEmail ports Hibernate's @Email check: empty is valid (only
// @NotBlank rejects it), the split is at the last '@', the local part is at
// most 64 characters, domain labels at most 63 and the domain at most 255.
func IsWellFormedEmail(s string) bool {
	if s == "" {
		return true
	}
	at := strings.LastIndexByte(s, '@')
	if at < 0 {
		return false
	}
	local, domainPart := s[:at], s[at+1:]
	if utf16Len(local) > 64 || !localPartRe.MatchString(local) {
		return false
	}
	if strings.HasSuffix(domainPart, ".") || !emailDomainR.MatchString(domainPart) {
		return false
	}
	if len(domainPart) > 255 {
		return false
	}
	if !strings.HasPrefix(domainPart, "[") {
		for _, label := range strings.Split(domainPart, ".") {
			if len(label) > 63 {
				return false
			}
		}
	}
	return true
}

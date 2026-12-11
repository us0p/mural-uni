package domain_test

import (
	"strings"
	"testing"
	"time"

	"mural-uni.local/college-api-go/internal/domain"
)

func TestIsWellFormedEmail(t *testing.T) {
	valid := []string{
		"", // @Email accepts empty; @NotBlank rejects it
		"a@b", "alice@example.com", "first.last+tag@sub.example.co", "user@[127.0.0.1]",
		"josé@exemplo.com.br", `"quoted name"@example.com`,
	}
	invalid := []string{
		"plain", "@example.com", "a@b@example.com", "a@", "a@example.", "a..b@example.com", ".a@example.com",
		"a b@example.com", "a@-example.com", "a@exa mple.com",
		strings.Repeat("a", 65) + "@example.com",
		"a@" + strings.Repeat("b", 64) + ".com",
	}
	for _, s := range valid {
		if !domain.IsWellFormedEmail(s) {
			t.Errorf("%q should be valid", s)
		}
	}
	for _, s := range invalid {
		if domain.IsWellFormedEmail(s) {
			t.Errorf("%q should be invalid", s)
		}
	}
}

func TestNotBlankUsesJavaTrim(t *testing.T) {
	// String.trim() strips only chars <= U+0020; a no-break space is not blank.
	if err := domain.ValidateLogin("\t\n ", "x"); err == nil {
		t.Fatal("whitespace username must be blank")
	}
	if err := domain.ValidateLogin(" ", "x"); err != nil {
		t.Fatalf("NBSP is not blank for Hibernate: %v", err)
	}
}

func TestUserInputLengthsCountUTF16(t *testing.T) {
	in := domain.UserInput{Username: strings.Repeat("😀", 10), Email: "a@b.com", RoleID: new(int)}
	if err := in.Validate(); err != nil {
		t.Fatalf("10 emoji = 20 UTF-16 units: %v", err)
	}
	in.Username += "a"
	if err := in.Validate(); err == nil || err.Error() != "username: size must be between 0 and 20" {
		t.Fatalf("got %v", err)
	}
}

func TestNewUserPage(t *testing.T) {
	tests := []struct {
		total     int64
		size      int
		wantPages int
	}{{0, 10, 0}, {1, 10, 1}, {10, 10, 1}, {11, 10, 2}, {21, 20, 2}}
	for _, tt := range tests {
		p := domain.NewUserPage(nil, 0, tt.size, tt.total)
		if p.TotalPages != tt.wantPages || p.Content == nil {
			t.Errorf("total %d size %d: %+v", tt.total, tt.size, p)
		}
	}
}

func TestUserQuery(t *testing.T) {
	if (domain.UserQuery{Search: " \t"}).HasSearch() || !(domain.UserQuery{Search: " a "}).HasSearch() {
		t.Fatal("blank search must not filter")
	}
	if got := (domain.UserQuery{Page: 3, Size: 20}).Offset(); got != 60 {
		t.Fatalf("offset %d", got)
	}
}

func TestHashResetTokenIsSHA256Hex(t *testing.T) {
	// echo -n abc | sha256sum
	if got := domain.HashResetToken("abc"); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatal(got)
	}
	raw, err := domain.NewRawResetToken()
	if err != nil || len(raw) != 64 || strings.Trim(raw, "0123456789abcdef") != "" {
		t.Fatalf("raw %q %v", raw, err)
	}
}

func TestResetTokenUsable(t *testing.T) {
	now := time.Now()
	used := now
	if !(domain.PasswordResetToken{ExpiresAt: now}).Usable(now) {
		t.Fatal("not before now: usable")
	}
	if (domain.PasswordResetToken{ExpiresAt: now.Add(-time.Nanosecond)}).Usable(now) {
		t.Fatal("expired")
	}
	if (domain.PasswordResetToken{ExpiresAt: now.Add(time.Hour), UsedAt: &used}).Usable(now) {
		t.Fatal("used")
	}
}

func TestPasswordEmails(t *testing.T) {
	m := domain.SetPasswordEmail("<ana>", "http://f/criar-senha?token=a&b")
	if m.Subject != "Defina sua senha - Portal Universitário" {
		t.Fatal(m.Subject)
	}
	for _, want := range []string{
		"Olá, &lt;ana&gt;!<br>",
		"Sua conta foi criada no Portal Universitário.<br>",
		`<a href="http://f/criar-senha?token=a&amp;b">http://f/criar-senha?token=a&amp;b</a>`,
		"Este link é válido por 24 horas. Após esse prazo será necessário solicitar um novo link ao administrador.",
		"Atenciosamente,<br>\nPortal Universitário</div>",
	} {
		if !strings.Contains(m.HTML, want) {
			t.Errorf("missing %q in %s", want, m.HTML)
		}
	}
	r := domain.PasswordResetEmail("ana", "http://f/redefinir-senha?token=x")
	if r.Subject != "Redefinição de senha - Portal Universitário" ||
		!strings.Contains(r.HTML, "Caso não tenha solicitado a redefinição, ignore este e-mail.") {
		t.Fatal(r)
	}
}

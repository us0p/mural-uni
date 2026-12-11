package password_test

import (
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"mural-uni.local/college-api-go/internal/infrastructure/password"
)

// Hashes produced by Spring's BCryptPasswordEncoder(12).
const (
	// V23__reset_admin_password: BCrypt(12) of "admin".
	springAdmin = "$2a$12$q8JkUh4WL73hb.3bF7L3huwC6KNMyQl0ixb5O2SRG5etBeBzLL7SO"
)

func TestMatchesSpringHash(t *testing.T) {
	h := password.New()
	if !h.Matches("admin", springAdmin) {
		t.Fatal("spring hash of admin should match")
	}
	if h.Matches("Admin", springAdmin) {
		t.Fatal("wrong password matched")
	}
}

func TestHashUsesCost12And2a(t *testing.T) {
	got, err := password.New().Hash("secret123")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, "$2a$12$") || len(got) != 60 {
		t.Fatalf("hash %q", got)
	}
	if cost, _ := bcrypt.Cost([]byte(got)); cost != password.Cost {
		t.Fatalf("cost %d", cost)
	}
}

func TestTruncatesAt72Bytes(t *testing.T) {
	h := password.NewWithCost(bcrypt.MinCost)
	long := strings.Repeat("a", 72)
	hash, err := h.Hash(long + "tail-ignored")
	if err != nil {
		t.Fatalf("long passwords must be accepted: %v", err)
	}
	if !h.Matches(long, hash) || !h.Matches(long+"different", hash) {
		t.Fatal("only the first 72 bytes count")
	}
	if h.Matches(long[:71], hash) {
		t.Fatal("71 bytes must not match")
	}
	// Multi-byte: 36 × "é" is 72 bytes; a 37th rune is ignored.
	accents := strings.Repeat("é", 36)
	hash, err = h.Hash(accents + "é")
	if err != nil || !h.Matches(accents, hash) {
		t.Fatalf("byte truncation: %v", err)
	}
}

func TestMalformedHashesNeverMatch(t *testing.T) {
	h := password.New()
	for _, hash := range []string{"", "plain", "$2a$12$short"} {
		if h.Matches("x", hash) {
			t.Fatalf("%q matched", hash)
		}
	}
}

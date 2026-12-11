package jwt

import (
	"crypto/hmac"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	gojwt "github.com/golang-jwt/jwt/v5"

	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/authn"
)

// Compile-time check that the adapter satisfies the use-case port.
var _ authn.TokenVerifier = (*Service)(nil)

// Test-only secrets.
const (
	secret32 = "0123456789abcdef0123456789abcdef"
	secret48 = secret32 + "0123456789abcdef"
	secret57 = secret48 + "012345678"
	secret64 = secret32 + secret32
)

var epoch = time.Unix(1_700_000_000, 0)

func at(t time.Time) func() time.Time { return func() time.Time { return t } }

func creds(user string, id, version int, role string) domain.Credentials {
	return domain.Credentials{Principal: domain.Principal{Username: user, UserID: id, Role: role}, TokenVersion: version}
}

func TestAlgorithmFollowsKeyLengthLikeJJWT(t *testing.T) {
	for secret, want := range map[string]string{secret32: "HS256", secret48: "HS384", secret57: "HS384", secret64: "HS512"} {
		s, err := New(secret, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.method.Alg(); got != want {
			t.Errorf("len %d: got %s, want %s", len(secret), got, want)
		}
	}
	if _, err := New("short", time.Hour); !errors.Is(err, ErrWeakKey) {
		t.Fatalf("want ErrWeakKey, got %v", err)
	}
}

func TestIssueVerifyRoundTrip(t *testing.T) {
	s, _ := newWithClock(secret57, 24*time.Hour, at(epoch))
	tok, err := s.Issue(creds("alice", 7, 3, domain.RoleAluno))
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Verify(tok)
	if err != nil || got != creds("alice", 7, 3, domain.RoleAluno) {
		t.Fatalf("got %+v %v", got, err)
	}
}

func TestPayloadUsesIntegerClaims(t *testing.T) {
	s, _ := New(secret32, time.Hour)
	tok, _ := s.Issue(creds("bob", 12, 1, domain.RoleAdmin))
	payload, _ := base64.RawURLEncoding.DecodeString(strings.Split(tok, ".")[1])
	for _, want := range []string{`"userId":12`, `"tokenVersion":1`, `"role":"admin"`, `"sub":"bob"`, `"exp":`, `"iat":`} {
		if !strings.Contains(string(payload), want) {
			t.Errorf("payload %s missing %s", payload, want)
		}
	}
}

// javaStyleToken signs a token the way jjwt does, without the Go library.
func javaStyleToken(secret, payload string) string {
	enc := base64.RawURLEncoding
	input := enc.EncodeToString([]byte(`{"alg":"HS512"}`)) + "." + enc.EncodeToString([]byte(payload))
	mac := hmac.New(sha512.New, []byte(secret))
	mac.Write([]byte(input))
	return input + "." + enc.EncodeToString(mac.Sum(nil))
}

func TestVerifyAcceptsTokensFromJavaService(t *testing.T) {
	s, _ := newWithClock(secret64, time.Hour, at(epoch.Add(100*time.Second)))
	tok := javaStyleToken(secret64, `{"sub":"llopes","userId":1,"role":"admin","tokenVersion":4,"iat":1700000000,"exp":1700086400}`)
	got, err := s.Verify(tok)
	if err != nil || got != creds("llopes", 1, 4, "admin") {
		t.Fatalf("got %+v %v", got, err)
	}
}

func TestVerifyRejects(t *testing.T) {
	s, _ := newWithClock(secret32, time.Hour, at(epoch))
	other, _ := newWithClock(secret64, time.Hour, at(epoch))
	foreign, _ := other.Issue(creds("x", 1, 1, "admin"))
	old, _ := newWithClock(secret32, time.Hour, at(epoch.Add(-2*time.Hour)))
	expired, _ := old.Issue(creds("x", 1, 1, "admin"))
	none, _ := gojwt.NewWithClaims(gojwt.SigningMethodNone, gojwt.MapClaims{"sub": "x", "exp": epoch.Add(time.Hour).Unix()}).
		SignedString(gojwt.UnsafeAllowNoneSignatureType)
	noExp := javaStyleToken(secret32, `{"sub":"x","userId":1}`)

	for name, tok := range map[string]string{
		"wrong key": foreign, "expired": expired, "alg none": none, "missing exp": noExp, "garbage": "a.b.c",
	} {
		if _, err := s.Verify(tok); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

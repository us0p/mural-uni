package domain_test

import (
	"errors"
	"testing"

	"mural-uni.local/college-api-go/internal/domain"
)

func TestSanitizeFileName(t *testing.T) {
	got := domain.SanitizeFileName("a\"b\\c/d:e*f?g<h>i|j\rk\nl ç.pdf")
	if want := "a_b_c_d_e_f_g_h_i_j_k_l ç.pdf"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestStorageKey(t *testing.T) {
	for in, want := range map[string]string{
		"uuid_a.pdf": "uuid_a.pdf",
		"https://bucket.s3.amazonaws.com/documents/uuid_a.pdf": "uuid_a.pdf",
		"x/":  "",
		"":    "",
		"/..": "..",
	} {
		if got := domain.StorageKey(in); got != want {
			t.Errorf("StorageKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestInvalidDocumentError(t *testing.T) {
	err := error(&domain.InvalidDocumentError{Message: "File must not be empty"})
	if err.Error() != "File must not be empty" || !errors.Is(err, domain.ErrInvalid) {
		t.Fatal(err)
	}
}

package authn_test

import (
	"context"
	"errors"
	"testing"

	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/authn"
)

type fakeVerifier map[string]domain.Credentials

func (f fakeVerifier) Verify(token string) (domain.Credentials, error) {
	c, ok := f[token]
	if !ok {
		return domain.Credentials{}, errors.New("bad signature")
	}
	return c, nil
}

var errDB = errors.New("db down")

type fakeVersions map[int]int

func (f fakeVersions) TokenVersion(_ context.Context, id int) (int, error) {
	if id == 999 {
		return 0, errDB
	}
	v, ok := f[id]
	if !ok {
		return 0, domain.ErrNotFound
	}
	return v, nil
}

func creds(id, version int) domain.Credentials {
	return domain.Credentials{
		Principal:    domain.Principal{Username: "u", UserID: id, Role: domain.RoleAluno},
		TokenVersion: version,
	}
}

func TestAuthenticate(t *testing.T) {
	a := authn.NewAuthenticator(
		fakeVerifier{"ok": creds(1, 2), "revoked": creds(1, 1), "deleted": creds(7, 1), "broken-db": creds(999, 1)},
		fakeVersions{1: 2},
	)
	ctx := context.Background()

	p, err := a.Authenticate(ctx, "ok")
	if err != nil || p.UserID != 1 || p.Role != domain.RoleAluno {
		t.Fatalf("valid token: %+v %v", p, err)
	}

	for _, tok := range []string{"", "forged", "revoked", "deleted"} {
		if _, err := a.Authenticate(ctx, tok); !errors.Is(err, domain.ErrUnauthenticated) {
			t.Errorf("%q: want ErrUnauthenticated, got %v", tok, err)
		}
	}

	_, err = a.Authenticate(ctx, "broken-db")
	if !errors.Is(err, errDB) || errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("infrastructure failures must surface distinctly, got %v", err)
	}
}

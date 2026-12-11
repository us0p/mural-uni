// Package password hashes passwords with bcrypt exactly like Spring
// Security 6.3's BCryptPasswordEncoder(12): $2a$ hashes, cost 12, and
// passwords silently truncated to their first 72 UTF-8 bytes (Go's bcrypt
// rejects longer input instead, so the truncation happens here).
package password

import (
	"golang.org/x/crypto/bcrypt"
)

// Cost is the legacy BCryptPasswordEncoder strength.
const Cost = 12

// maxBytes is the bcrypt key limit.
const maxBytes = 72

// Bcrypt implements the use-case PasswordHasher ports.
type Bcrypt struct{ cost int }

// New returns a hasher with cost 12.
func New() *Bcrypt { return &Bcrypt{cost: Cost} }

// NewWithCost returns a hasher with another cost (tests use bcrypt.MinCost).
func NewWithCost(cost int) *Bcrypt { return &Bcrypt{cost: cost} }

// Hash returns a $2a$ bcrypt hash of the first 72 bytes of password.
func (b *Bcrypt) Hash(password string) (string, error) {
	h, err := bcrypt.GenerateFromPassword(truncate(password), b.cost)
	return string(h), err
}

// Matches reports whether password matches hash. Malformed or empty hashes
// never match (Spring logs and returns false).
func (b *Bcrypt) Matches(password, hash string) bool {
	if hash == "" {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), truncate(password)) == nil
}

func truncate(password string) []byte {
	p := []byte(password)
	if len(p) > maxBytes {
		p = p[:maxBytes]
	}
	return p
}

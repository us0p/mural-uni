// Package domain holds the enterprise business rules: entities, value rules and
// domain errors. It depends on the standard library only; every other layer
// depends on it, never the other way round.
package domain

import (
	"errors"
	"fmt"
)

// Sentinel errors. Outer layers translate them (e.g. to HTTP status codes).
var (
	ErrNotFound        = errors.New("not found")
	ErrConflict        = errors.New("conflict")
	ErrForbidden       = errors.New("forbidden")
	ErrUnauthenticated = errors.New("unauthenticated")
	ErrInvalid         = errors.New("invalid")
)

// NotFoundError identifies a missing entity. Its message matches the legacy
// ResourceNotFoundException ("NoticeCategory not found with id: 5").
type NotFoundError struct {
	Resource string
	ID       int
}

func (e *NotFoundError) Error() string {
	return fmt.Sprintf("%s not found with id: %d", e.Resource, e.ID)
}

// Is makes errors.Is(err, ErrNotFound) true.
func (*NotFoundError) Is(target error) bool { return target == ErrNotFound }

// ValidationError reports a rule violated by one input field.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Message }

// Is makes errors.Is(err, ErrInvalid) true.
func (*ValidationError) Is(target error) bool { return target == ErrInvalid }

// ForbiddenError is a business rule refusing an operation; Message is shown to
// the user verbatim (e.g. "Você não pode excluir sua própria conta.").
type ForbiddenError struct {
	Message string
}

func (e *ForbiddenError) Error() string { return e.Message }

// Is makes errors.Is(err, ErrForbidden) true.
func (*ForbiddenError) Is(target error) bool { return target == ErrForbidden }

// Package evidence defines the normalized data exchanged by release checks and adapters.
package evidence

import (
	"errors"
	"fmt"
	"time"
)

var (
	ErrNotFound         = errors.New("release metadata not found")
	ErrInvalid          = errors.New("invalid provider response")
	ErrRequest          = errors.New("provider request failed")
	ErrIdentityMismatch = fmt.Errorf("%w: release identity mismatch", ErrInvalid)
)

// Identity holds the validated public package coordinates for a check.
type Identity struct {
	Ecosystem    string
	OSVEcosystem string
	OSVName      string
	Name         string
}

// Release contains evidence about a single exact release.
type Release struct {
	PublishedAt      *time.Time
	Deprecated       bool
	Retracted        bool
	VerifiedIdentity bool
}

type AdvisoryRecord struct {
	ID        string
	Title     string
	Withdrawn bool
}

type AdvisoryPage struct {
	Records []AdvisoryRecord
	Next    string
}
